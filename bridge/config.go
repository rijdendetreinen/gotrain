package bridge

import (
	"context"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/rijdendetreinen/gotrain/stream"
	"github.com/spf13/viper"
)

// SetDefaults sets the default configuration for the bridge
func SetDefaults() {
	stream.SetDefaults()

	viper.SetDefault("source.envelopes.arrivals", "/RIG/InfoPlusDASInterface4")
	viper.SetDefault("source.envelopes.departures", "/RIG/InfoPlusDVSInterface4")
	viper.SetDefault("source.envelopes.services", "/RIG/InfoPlusRITInterface5")

	// How much history NATS retains
	viper.SetDefault("bridge.retention.arrivals", "6h")
	viper.SetDefault("bridge.retention.departures", "6h")
	viper.SetDefault("bridge.retention.services", "72h")
	viper.SetDefault("bridge.replicas", 1)
	viper.SetDefault("bridge.buffer", 100000)
}

// ensureStreams creates the streams, or updates them when the configuration has been changed
func ensureStreams(ctx context.Context, js jetstream.JetStream) error {
	for _, system := range stream.Systems {
		_, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
			Name:        stream.Name(system),
			Description: "InfoPlus " + system,
			Subjects:    []string{"infoplus." + system + ".>"},
			Storage:     jetstream.FileStorage,
			MaxAge:      viper.GetDuration("bridge.retention." + system),
			Replicas:    viper.GetInt("bridge.replicas"),
			Duplicates:  2 * time.Minute,
		})

		if err != nil {
			return fmt.Errorf("stream %s: %w", stream.Name(system), err)
		}
	}

	return nil
}
