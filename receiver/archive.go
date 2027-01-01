package receiver

import (
	"context"
	"errors"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/rijdendetreinen/gotrain/archiver"
	"github.com/rijdendetreinen/gotrain/models"
	"github.com/rijdendetreinen/gotrain/parsers"
	"github.com/rijdendetreinen/gotrain/stream"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

// archiveConsumer is the name under which NATS remembers which services have been archived
const archiveConsumer = "gotrain-archiver"

// archiveAckWait is how long NATS waits before it delivers a service again, when the archiver has disappeared
const archiveAckWait = 30 * time.Second

// archiveRetryInterval is the time between attempts to add a service to the archive queue
const archiveRetryInterval = time.Second

// ArchiveStream receives services from NATS, and adds them to the archive queue. Services are only acknowledged after
// they have been added to the queue, so the archiver continues where it left off when it is restarted.
func ArchiveStream(exit chan bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	nc, js, err := stream.Connect("gotrain-archiver")
	if err != nil {
		log.Fatal().Err(err).Msg("Could not set up NATS connection")
	}

	finished := make(chan struct{})

	go func() {
		defer close(finished)

		for ctx.Err() == nil {
			err := readArchiveStream(ctx, js)

			if ctx.Err() != nil {
				return
			}

			log.Warn().Err(err).Msg("Could not read stream, will retry")

			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}()

	<-exit
	log.Info().Msg("Shutting down receiver")
	cancel()
	<-finished

	// Make sure that the last acknowledgement is sent
	if err := nc.FlushTimeout(2 * time.Second); err != nil {
		log.Warn().Err(err).Msg("Could not confirm the last service. It may be archived twice")
	}
	nc.Close()
	log.Info().Msg("Receiver shut down")

	exit <- true
}

func readArchiveStream(ctx context.Context, js jetstream.JetStream) error {
	consumer, err := getArchiveConsumer(ctx, js)
	if err != nil {
		return err
	}

	messages, err := consumer.Messages(jetstream.PullMaxMessages(1))
	if err != nil {
		return err
	}
	defer messages.Stop()
	defer context.AfterFunc(ctx, messages.Stop)()

	for {
		msg, err := messages.Next()
		if err != nil {
			return err
		}

		if err := archiveMessage(ctx, msg, archiver.PushService); err != nil {
			return err
		}
	}
}

// getArchiveConsumer returns the existing consumer, or creates it when the archiver uses this stream for the first time
func getArchiveConsumer(ctx context.Context, js jetstream.JetStream) (jetstream.Consumer, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	services, err := js.Stream(ctx, stream.Name("services"))
	if err != nil {
		return nil, err
	}

	consumer, err := services.Consumer(ctx, archiveConsumer)

	if err == nil {
		info := consumer.CachedInfo()
		log.Info().Uint64("pending", info.NumPending).Msg("Archiver continues where it left off")

		if archived := info.AckFloor.Stream; archived > 0 && services.CachedInfo().State.FirstSeq > archived+1 {
			log.Error().Msg("Archiver was offline for too long: NATS has removed services which were not archived")
		}

		return consumer, nil
	}

	if !errors.Is(err, jetstream.ErrConsumerNotFound) {
		return nil, err
	}

	replayFrom := time.Now().Add(-viper.GetDuration("archive.replay"))
	log.Info().Time("from", replayFrom).Msg("Archiver uses this stream for the first time")

	return services.CreateConsumer(ctx, jetstream.ConsumerConfig{
		Durable:       archiveConsumer,
		Description:   "Services which have been added to the archive queue",
		FilterSubject: stream.DataSubject("services"),
		DeliverPolicy: jetstream.DeliverByStartTimePolicy,
		OptStartTime:  &replayFrom,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       archiveAckWait,
		// One at a time, so that services are always archived in the right order
		MaxAckPending: 1,
	})
}

// archiveMessage archives a single message. When the archive queue is not available, it waits until it is.
func archiveMessage(ctx context.Context, msg jetstream.Msg, push func(models.Service) error) error {
	service, err := parseService(msg.Data())
	if err != nil {
		// Trying again won't help
		log.Error().Err(err).Msg("Could not parse service message. Message ignored")
		return msg.Term()
	}

	failing := false

	for {
		err := push(service)
		if err == nil {
			if failing {
				log.Info().Msg("Archive queue is available again")
			}
			log.Debug().Str("ProductID", service.ProductID).Str("ServiceID", service.ID).Msg("Service archived")
			return msg.Ack()
		}

		if !failing {
			failing = true
			log.Error().Err(err).Str("ServiceID", service.ID).Msg("Could not add service to archive queue, will retry")
		}

		select {
		case <-ctx.Done():
			// Make it available immediately for the next start
			msg.Nak()
			return ctx.Err()
		case <-time.After(archiveRetryInterval):
			// We still need this message, so don't deliver it again. When NATS is unavailable this fails, and the
			// service could be archived twice.
			msg.InProgress()
		}
	}
}

func parseService(data []byte) (models.Service, error) {
	message, err := gunzip(data)
	if err != nil {
		return models.Service{}, err
	}

	return parsers.ParseRitMessage(message)
}
