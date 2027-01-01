// Package bridge forwards messages from the ZeroMQ server to NATS JetStream, which retains them.
// Servers can then request all messages from the last hours when they are (re)started.
package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/pebbe/zmq4"
	"github.com/rijdendetreinen/gotrain/stream"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

const heartbeatInterval = 5 * time.Second
const statisticsInterval = 5 * time.Minute
const flushTimeout = 10 * time.Second
const monitorAddress = "inproc://bridge-monitor"

// Bridge forwards messages from ZeroMQ to NATS
type Bridge struct {
	id        string
	envelopes map[string]string
	queue     chan *nats.Msg
	session   session
	dropping  bool
	forwarded int
}

// Run runs the bridge until the context is cancelled
func Run(ctx context.Context) error {
	if viper.GetString("source.server") == "" {
		return errors.New("no ZeroMQ server configured, set source.server")
	}

	bridge := &Bridge{
		id:        viper.GetString("bridge.id"),
		envelopes: make(map[string]string),
		queue:     make(chan *nats.Msg, viper.GetInt("bridge.buffer")),
	}

	if bridge.id == "" {
		bridge.id, _ = os.Hostname()
	}

	for _, system := range stream.Systems {
		envelope := viper.GetString("source.envelopes." + system)
		if envelope == "" {
			return errors.New("no envelope configured for " + system)
		}
		bridge.envelopes[system] = envelope
	}

	nc, js, err := stream.Connect("gotrain-bridge-" + bridge.id)
	if err != nil {
		return err
	}
	defer nc.Close()

	// The publisher continues after ctx is cancelled, in order to flush the queue
	publishCtx, cancelPublish := context.WithCancel(context.Background())
	defer cancelPublish()
	published := make(chan struct{})

	go func() {
		defer close(published)
		bridge.publish(publishCtx, js)
	}()

	err = bridge.receive(ctx)
	close(bridge.queue)

	select {
	case <-published:
	case <-time.After(flushTimeout):
		log.Error().Int("messages", len(bridge.queue)).Msg("NATS not available, queued messages are lost")
		cancelPublish()
		<-published
	}

	return err
}

// receive reads from ZeroMQ and puts all messages on the queue. All ZeroMQ sockets are used by this function only,
// since they may not be shared between goroutines.
func (bridge *Bridge) receive(ctx context.Context) error {
	subscriber, err := zmq4.NewSocket(zmq4.SUB)
	if err != nil {
		return err
	}
	defer subscriber.Close()

	subscriber.SetLinger(0)
	subscriber.SetRcvhwm(0) // The queue limits the number of messages, and keeps track of lost messages

	// Detect broken connections within 25 seconds
	subscriber.SetTcpKeepalive(1)
	subscriber.SetTcpKeepaliveIdle(10)
	subscriber.SetTcpKeepaliveIntvl(5)
	subscriber.SetTcpKeepaliveCnt(3)

	if err := subscriber.Monitor(monitorAddress, zmq4.EVENT_HANDSHAKE_SUCCEEDED|zmq4.EVENT_DISCONNECTED); err != nil {
		return err
	}

	monitor, err := zmq4.NewSocket(zmq4.PAIR)
	if err != nil {
		return err
	}
	defer monitor.Close()

	monitor.SetLinger(0)
	if err := monitor.Connect(monitorAddress); err != nil {
		return err
	}

	for _, envelope := range bridge.envelopes {
		if err := subscriber.SetSubscribe(envelope); err != nil {
			return err
		}
	}

	server := viper.GetString("source.server")
	if err := subscriber.Connect(server); err != nil {
		return err
	}
	log.Info().Str("host", server).Str("bridge", bridge.id).Msg("Bridge started")

	poller := zmq4.NewPoller()
	poller.Add(subscriber, zmq4.POLLIN)
	poller.Add(monitor, zmq4.POLLIN)

	lastHeartbeat := time.Now()
	lastStatistics := time.Now()

	for ctx.Err() == nil {
		polled, err := poller.Poll(500 * time.Millisecond)
		if err != nil {
			continue // Interrupted by a signal
		}

		for _, item := range polled {
			if item.Socket == monitor {
				bridge.handleEvent(monitor)
			} else if message, err := subscriber.RecvMessageBytes(zmq4.DONTWAIT); err == nil {
				bridge.handleMessage(message, time.Now())
			}
		}

		if time.Since(lastHeartbeat) >= heartbeatInterval {
			lastHeartbeat = time.Now()
			bridge.heartbeat()
		}

		if time.Since(lastStatistics) >= statisticsInterval {
			lastStatistics = time.Now()
			log.Info().Int("messages", bridge.forwarded).Int("queued", len(bridge.queue)).Msg("Messages forwarded")
			bridge.forwarded = 0
		}
	}

	log.Info().Msg("Shutting down bridge")
	bridge.heartbeat()

	return nil
}

func (bridge *Bridge) handleEvent(monitor *zmq4.Socket) {
	event, address, _, err := monitor.RecvEvent(zmq4.DONTWAIT)
	if err != nil {
		return
	}

	switch event {
	case zmq4.EVENT_HANDSHAKE_SUCCEEDED:
		log.Info().Str("address", address).Msg("Connected to ZeroMQ server")
		bridge.session.connect(time.Now())
	case zmq4.EVENT_DISCONNECTED:
		log.Warn().Str("address", address).Msg("Disconnected from ZeroMQ server")
		bridge.heartbeat()
		bridge.session.disconnect()
	}
}

func (bridge *Bridge) handleMessage(message [][]byte, now time.Time) {
	bridge.session.message(now)

	if len(message) < 2 {
		return
	}

	for system, envelope := range bridge.envelopes {
		if strings.HasPrefix(string(message[0]), envelope) {
			msg := nats.NewMsg(stream.DataSubject(system))
			msg.Data = message[1]
			msg.Header.Set(stream.HeaderReceived, now.UTC().Format(time.RFC3339Nano))

			// Multiple bridges receive the same messages. NATS only stores the first one with this ID.
			hash := sha256.Sum256(message[1])
			msg.Header.Set(jetstream.MsgIDHeader, hex.EncodeToString(hash[:16]))

			bridge.enqueue(msg, now)
			return
		}
	}

	log.Warn().Str("envelope", string(message[0])).Msg("Unknown envelope")
}

func (bridge *Bridge) enqueue(msg *nats.Msg, now time.Time) {
	select {
	case bridge.queue <- msg:
		bridge.forwarded++
		if bridge.dropping {
			bridge.dropping = false
			log.Info().Msg("Queue is available again")
		}
	default:
		bridge.session.lost(now)
		if !bridge.dropping {
			bridge.dropping = true
			log.Error().Msg("Queue is full, messages are lost")
		}
	}
}

// heartbeat puts a heartbeat on the queue for every stream. It is queued behind the messages it vouches for, so once
// it is stored, those messages are stored as well.
func (bridge *Bridge) heartbeat() {
	since, until, ok := bridge.session.covered(time.Now())
	if !ok {
		return
	}

	data, _ := json.Marshal(stream.Heartbeat{Bridge: bridge.id, Since: since.UTC(), Until: until.UTC()})

	for _, system := range stream.Systems {
		msg := nats.NewMsg(stream.HeartbeatSubject(system))
		msg.Data = data

		select {
		case bridge.queue <- msg:
		default: // Queue is full; a later heartbeat covers the same period
		}
	}
}

// publish stores all messages from the queue in NATS, one by one. Every message is retried until it is stored.
func (bridge *Bridge) publish(ctx context.Context, js jetstream.JetStream) {
	streamsReady := false
	failing := false

	for msg := range bridge.queue {
		for {
			err := bridge.store(ctx, js, msg, &streamsReady)
			if err == nil {
				if failing {
					failing = false
					log.Info().Int("queued", len(bridge.queue)).Msg("Storing messages in NATS again")
				}
				break
			}

			if ctx.Err() != nil {
				return
			}

			if !failing {
				failing = true
				log.Error().Err(err).Msg("Could not store message in NATS, will retry")
			}

			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

func (bridge *Bridge) store(ctx context.Context, js jetstream.JetStream, msg *nats.Msg, streamsReady *bool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if !*streamsReady {
		if err := ensureStreams(ctx, js); err != nil {
			return err
		}
		*streamsReady = true
	}

	_, err := js.PublishMsg(ctx, msg)
	if err != nil {
		// The stream could be gone, so check again before the next attempt
		*streamsReady = false
	}

	return err
}
