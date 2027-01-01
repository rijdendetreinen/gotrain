// Command gotrain-bridge forwards all messages from the ZeroMQ server to NATS JetStream.
// It is a separate program, so that it can run on a server without GoTrain itself.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rijdendetreinen/gotrain/bridge"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	configFile := flag.String("config", "", "config file")
	verbose := flag.Bool("verbose", false, "verbose")
	showVersion := flag.Bool("version", false, "show version")
	flag.Parse()

	fullVersion := fmt.Sprintf("%v (%v; built %v)", version, commit, date)

	if *showVersion {
		fmt.Println("GoTrain bridge " + fullVersion)
		return
	}

	log.Logger = log.Output(zerolog.ConsoleWriter{Out: os.Stderr, TimeFormat: time.RFC3339})
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	if *verbose {
		zerolog.SetGlobalLevel(zerolog.DebugLevel)
	}

	if err := loadConfig(*configFile); err != nil {
		log.Fatal().Err(err).Msg("Could not read config file")
	}

	log.Info().Msgf("GoTrain bridge %v starting", fullVersion)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := bridge.Run(ctx); err != nil {
		log.Fatal().Err(err).Msg("Bridge failed")
	}

	log.Warn().Msg("Exiting")
}

// loadConfig reads the config file. The file is optional, unless it is given explicitly: everything can also be
// configured with environment variables.
func loadConfig(file string) error {
	bridge.SetDefaults()
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	if file != "" {
		viper.SetConfigFile(file)
	} else {
		viper.SetConfigName("bridge")
		viper.AddConfigPath("/etc/gotrain/")
		viper.AddConfigPath("$HOME/.gotrain")
		viper.AddConfigPath("./config")
	}

	err := viper.ReadInConfig()

	var notFound viper.ConfigFileNotFoundError
	if file == "" && errors.As(err, &notFound) {
		return nil
	}
	if err == nil {
		log.Info().Str("file", viper.ConfigFileUsed()).Msg("Using config file")
	}

	return err
}
