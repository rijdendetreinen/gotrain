package cmd

import (
	"github.com/rijdendetreinen/gotrain/stream"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

// useNats returns whether messages are received through NATS, instead of directly from the ZeroMQ server
func useNats() bool {
	switch source := viper.GetString("source.type"); source {
	case "", "zmq":
		return false
	case "nats":
		stream.SetDefaults()
		return true
	default:
		log.Fatal().Str("type", source).Msg("Unknown source type, use zmq or nats")
		return false
	}
}
