package cmd

import (
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rijdendetreinen/gotrain/api"
	"github.com/rijdendetreinen/gotrain/models"
	"github.com/rijdendetreinen/gotrain/prometheus_interface"
	"github.com/rijdendetreinen/gotrain/receiver"
	"github.com/rijdendetreinen/gotrain/stores"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var serverCommand = &cobra.Command{
	Use:   "server",
	Short: "Start server",
	Long:  `Start the GoTrain server, which starts receiving new data and starts the REST API.`,
	Run: func(cmd *cobra.Command, args []string) {
		startServer(cmd)
	},
}

func init() {
	RootCmd.AddCommand(serverCommand)
}

var exitReceiverChannel = make(chan bool)
var exitRestAPI = make(chan bool)
var cleanupTicker *time.Ticker
var downtimeDetectorTicker *time.Ticker
var autoSaveTicker *time.Ticker

func startServer(cmd *cobra.Command) {
	initLogger(cmd)

	log.Info().Msgf("GoTrain %v starting", Version.VersionStringLong())

	replacer := strings.NewReplacer(".", "_")
	viper.SetEnvKeyReplacer(replacer)

	signalChan := make(chan os.Signal, 1)
	shutdownFinished := make(chan struct{})

	signal.Notify(signalChan, os.Interrupt)
	signal.Notify(signalChan, syscall.SIGTERM)

	initStores()
	initLinePresentations()

	go func() {
		sig := <-signalChan
		log.Warn().Msgf("Received signal: %+v, shutting down", sig)
		signal.Reset()
		shutdown()
		close(shutdownFinished)
	}()

	receiver.ProcessStores = true
	receiver.ArchiveServices = false

	go receiver.ReceiveData(exitReceiverChannel)

	apiAddress := viper.GetString("api.address")
	go api.ServeAPI(apiAddress, exitRestAPI)

	if viper.GetBool("prometheus.enabled") {
		prometheus_interface.SetupPrometheus()
		prometheus_interface.StartPrometheusInterface()
	}

	setupCleanupScheduler()
	setupDowntimeDetector()
	setupAutoSave()

	<-shutdownFinished
	log.Warn().Msg("Exiting")
}

func setupCleanupScheduler() {
	cleanupTicker := time.NewTicker(1 * time.Minute)
	log.Debug().Msg("Cleanup scheduler set up")

	go func() {
		for {
			<-cleanupTicker.C
			stores.CleanUp()
		}
	}()
}

func setupDowntimeDetector() {
	downtimeDetectorTicker := time.NewTicker(20 * time.Second)
	log.Debug().Msg("Downtime detector set up")

	go func() {
		for {
			<-downtimeDetectorTicker.C
			stores.TakeMeasurements()
		}
	}()
}

func setupAutoSave() {
	autoSaveTicker := time.NewTicker(12 * time.Hour)
	log.Debug().Msg("Autosave set up")

	go func() {
		for {
			<-autoSaveTicker.C
			log.Info().Msg("Auto-saving stores")
			log.Info().Msgf("Current inventory: %d arrivals, %d departures, %d services",
				stores.Stores.ArrivalStore.GetNumberOfArrivals(),
				stores.Stores.DepartureStore.GetNumberOfDepartures(),
				stores.Stores.ServiceStore.GetNumberOfServices())
			stores.SaveStores()
		}
	}()
}

func initStores() {
	stores.InitializeStores()

	if viper.IsSet("stores.location") {
		stores.StoresDataDirectory = viper.GetString("stores.location")
	}

	if _, err := os.Stat(stores.StoresDataDirectory); os.IsNotExist(err) {
		log.Error().Str("directory", stores.StoresDataDirectory).Msg("Data directory does not exist; not loading stores")
	} else {
		log.Info().Str("directory", stores.StoresDataDirectory).Msg("Data directory initialized")

		log.Info().Msg("Reading saved store contents...")
		stores.LoadStores()
	}
}

func initLinePresentations() {
	path := viper.GetString("lines.presentation_file")
	if path == "" {
		log.Info().Msg("No line presentation file configured; line colours disabled")
		return
	}

	count, err := models.LoadLinePresentationsFile(path)
	if err != nil {
		log.Error().Err(err).Str("file", path).Msg("Can't load line presentation file; line colours disabled")
		return
	}

	log.Info().Str("file", path).Msgf("Loaded presentation of %d lines", count)
}

func shutdown() {
	log.Warn().Msg("Shutting down")

	if cleanupTicker != nil {
		cleanupTicker.Stop()
	}

	if downtimeDetectorTicker != nil {
		downtimeDetectorTicker.Stop()
	}

	if autoSaveTicker != nil {
		autoSaveTicker.Stop()
	}

	exitRestAPI <- true
	exitReceiverChannel <- true

	<-exitRestAPI
	<-exitReceiverChannel

	log.Info().Msg("Saving store contents...")
	stores.SaveStores()
}
