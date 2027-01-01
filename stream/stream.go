// Package stream contains everything the bridge and its consumers (server, archiver) share when messages are
// distributed through NATS JetStream: the stream layout, the configuration and the heartbeats.
package stream

import (
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

// Systems are the InfoPlus systems. Each system has its own stream, so that each can have its own retention.
var Systems = []string{"arrivals", "departures", "services"}

// HeaderReceived is the message header with the time at which the bridge received the message
const HeaderReceived = "Gotrain-Received"

// Heartbeat is published regularly by each bridge, to every stream. It states that the bridge was connected to the
// upstream server for the whole period, and that everything received in that period is already in the stream.
type Heartbeat struct {
	Bridge string    `json:"bridge"`
	Since  time.Time `json:"since"`
	Until  time.Time `json:"until"`
}

// Name returns the stream name for a system
func Name(system string) string {
	return "INFOPLUS_" + strings.ToUpper(system)
}

// DataSubject returns the subject for the (gzipped) messages of a system
func DataSubject(system string) string {
	return "infoplus." + system + ".data"
}

// HeartbeatSubject returns the subject for the heartbeats in the stream of a system
func HeartbeatSubject(system string) string {
	return "infoplus." + system + ".heartbeat"
}

// SetDefaults sets the default configuration
func SetDefaults() {
	viper.SetDefault("nats.url", nats.DefaultURL)

	// How much history a server requests. Arrivals and departures are first announced about 70 minutes in advance;
	// services are announced much earlier.
	viper.SetDefault("nats.replay.arrivals", "4h")
	viper.SetDefault("nats.replay.departures", "4h")
	viper.SetDefault("nats.replay.services", "48h")

	// How much history the archiver processes when it uses NATS for the first time. After that, it continues where it
	// left off.
	viper.SetDefault("archive.replay", "1h")
}

// Connect connects to NATS. The connection is retried forever, also when NATS is not available yet.
func Connect(name string) (*nats.Conn, jetstream.JetStream, error) {
	options := []nats.Option{
		nats.Name(name),
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(time.Second),
		// Detect dead connections within about 20 seconds
		nats.PingInterval(10 * time.Second),
		nats.MaxPingsOutstanding(2),
		nats.ConnectHandler(func(nc *nats.Conn) {
			log.Info().Str("url", nc.ConnectedUrlRedacted()).Msg("Connected to NATS")
		}),
		nats.ReconnectHandler(func(nc *nats.Conn) {
			log.Info().Str("url", nc.ConnectedUrlRedacted()).Msg("Reconnected to NATS")
		}),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			log.Warn().Err(err).Msg("Disconnected from NATS")
		}),
	}

	if credentials := viper.GetString("nats.credentials"); credentials != "" {
		options = append(options, nats.UserCredentials(credentials))
	}

	nc, err := nats.Connect(viper.GetString("nats.url"), options...)
	if err != nil {
		return nil, nil, err
	}

	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, nil, err
	}

	return nc, js, nil
}
