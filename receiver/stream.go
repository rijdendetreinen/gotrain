package receiver

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/rijdendetreinen/gotrain/stores"
	"github.com/rijdendetreinen/gotrain/stream"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

// stallTimeout is how long a stream may be silent before we check whether we are missing messages.
// Streams are never silent for long, because of the heartbeats.
const stallTimeout = 30 * time.Second

var errStalled = errors.New("consumer is out of sync with the stream")

// ReceiveStream receives all data from NATS. It first processes the messages which were sent before the server was
// started, and continues with new messages.
func ReceiveStream(exit chan bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	nc, js, err := stream.Connect("gotrain-server")
	if err != nil {
		log.Fatal().Err(err).Msg("Could not set up NATS connection")
	}

	var receivers sync.WaitGroup

	for _, system := range stream.Systems {
		receivers.Add(1)
		go func() {
			defer receivers.Done()
			receiveSystem(ctx, js, system)
		}()
	}

	<-exit
	log.Info().Msg("Shutting down receiver")
	cancel()
	receivers.Wait()
	nc.Close()
	log.Info().Msg("Receiver shut down")

	exit <- true
}

// storeFor returns the store for a system
func storeFor(system string) *stores.Store {
	switch system {
	case "arrivals":
		return &stores.Stores.ArrivalStore.Store
	case "departures":
		return &stores.Stores.DepartureStore.Store
	default:
		return &stores.Stores.ServiceStore.Store
	}
}

// receiveSystem keeps reading the stream of a single system. When reading fails, it starts over with replaying the
// history: the stores ignore everything they already have.
func receiveSystem(ctx context.Context, js jetstream.JetStream, system string) {
	storeFor(system).SetHistory(stores.History{})

	for ctx.Err() == nil {
		err := readStream(ctx, js, system)

		if ctx.Err() != nil {
			return
		}

		log.Warn().Err(err).Str("system", system).Msg("Could not read stream, will retry")

		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

func readStream(ctx context.Context, js jetstream.JetStream, system string) error {
	started := time.Now()
	replayFrom := started.Add(-viper.GetDuration("nats.replay." + system))

	setupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	consumer, err := js.OrderedConsumer(setupCtx, stream.Name(system), jetstream.OrderedConsumerConfig{
		DeliverPolicy: jetstream.DeliverByStartTimePolicy,
		OptStartTime:  &replayFrom,
	})
	if err != nil {
		return err
	}

	messages, err := consumer.Messages()
	if err != nil {
		return err
	}
	defer messages.Stop()

	// Next() does not return while the consumer is being restored, so stop it when shutting down
	defer context.AfterFunc(ctx, messages.Stop)()

	log.Info().Str("system", system).Time("from", replayFrom).Msg("Replaying messages")

	store := storeFor(system)
	tracker := stream.Tracker{MinAverage: store.DowntimeDetection.CurrentMinimumAverage}
	caughtUp := false
	processed := 0
	var lastSequence uint64

	for {
		msg, err := messages.Next(jetstream.NextMaxWait(stallTimeout))

		if errors.Is(err, nats.ErrTimeout) {
			if isStalled(ctx, js, system, lastSequence) {
				return errStalled
			}
			continue
		}
		if err != nil {
			return err
		}

		metadata, err := msg.Metadata()
		if err != nil {
			return err
		}

		lastSequence = metadata.Sequence.Stream
		tracker.Next(lastSequence, metadata.Timestamp)

		if msg.Subject() == stream.DataSubject(system) {
			receivedAt, err := time.Parse(time.RFC3339Nano, msg.Headers().Get(stream.HeaderReceived))
			if err != nil {
				receivedAt = metadata.Timestamp
			}

			processMessage(system, msg.Data())
			tracker.Message(receivedAt)
			processed++
		} else {
			var heartbeat stream.Heartbeat

			if err := json.Unmarshal(msg.Data(), &heartbeat); err != nil {
				log.Error().Err(err).Msg("Invalid heartbeat")
			} else {
				tracker.Heartbeat(heartbeat)
			}
		}

		if !caughtUp && (metadata.NumPending == 0 || metadata.Timestamp.After(started)) {
			// Hide everything that has departed or arrived in the meantime
			stores.CleanUp()

			caughtUp = true
			log.Info().
				Str("system", system).
				Int("messages", processed).
				Dur("duration", time.Since(started)).
				Time("complete_since", tracker.Since()).
				Msg("Replay finished")
		}

		store.SetHistory(stores.History{
			Since:        tracker.Since(),
			Until:        tracker.Until(),
			CaughtUp:     caughtUp,
			Insufficient: tracker.Insufficient(),
		})
	}
}

// isStalled returns whether the stream contains other messages than we have received. This happens for example
// when the stream has been recreated.
func isStalled(ctx context.Context, js jetstream.JetStream, system string, lastSequence uint64) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	current, err := js.Stream(ctx, stream.Name(system))
	if errors.Is(err, jetstream.ErrStreamNotFound) {
		return true
	}
	if err != nil {
		return false // NATS is not available. The consumer continues where it left off when it returns
	}

	return current.CachedInfo().State.LastSeq != lastSequence
}
