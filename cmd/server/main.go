package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/ThreeDotsLabs/watermill/message"

	"github.com/pj-hoakari/tolo-observation/internal/application"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
	connectinfra "github.com/pj-hoakari/tolo-observation/internal/infra/connect"
	dbinfra "github.com/pj-hoakari/tolo-observation/internal/infra/db"
	"github.com/pj-hoakari/tolo-observation/internal/infra/httpapi"
	pubsubinfra "github.com/pj-hoakari/tolo-observation/internal/infra/pubsub"
	"github.com/pj-hoakari/tolo-observation/internal/logging"
	"github.com/pj-hoakari/tolo-observation/internal/telemetry"
)

const (
	defaultAddr                     = ":8080"
	defaultLogLevel                 = "info"
	defaultHeartbeatTimeout         = 30 * time.Second
	defaultObservationWindow        = time.Minute
	defaultOptimizeTimeout          = 30 * time.Second
	graphTimeout                    = 5 * time.Second
	defaultOperationTimeout         = 5 * time.Second
	defaultHoldThreshold            = 0.8
	defaultHoldMinDevices           = 10
	defaultHoldMaxDuration          = 5 * time.Minute
	defaultStreamMaxAge             = 24 * time.Hour
	defaultObservationCycleInterval = 30 * time.Second
	dangerFlagSnapshotMaxAgeCycles  = 2
	shutdownTimeout                 = 10 * time.Second
	readHeaderTimeout               = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		// run() installs the default logger itself, so a failure before that
		// point is reported by slog's own handler on stderr instead.
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	logger, err := newLogger()
	if err != nil {
		return err
	}

	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	addr := getenv("SERVER_ADDR", defaultAddr)
	jwtSettings := connectinfra.DefaultJWTSettings()
	jwtSettings.JWKSURL = getenv("INTERNAL_JWKS_URL", jwtSettings.JWKSURL)
	jwtSettings.Issuer = getenv("INTERNAL_JWT_ISSUER", jwtSettings.Issuer)
	jwtSettings.Audience = getenv("INTERNAL_JWT_AUDIENCE", jwtSettings.Audience)

	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}

	heartbeatTimeout, err := time.ParseDuration(getenv("HEARTBEAT_TIMEOUT", defaultHeartbeatTimeout.String()))
	if err != nil {
		return fmt.Errorf("read HEARTBEAT_TIMEOUT: %w", err)
	}

	graphAuthoringURL := os.Getenv("GRAPH_AUTHORING_URL")
	if graphAuthoringURL == "" {
		return errors.New("GRAPH_AUTHORING_URL is required")
	}

	flowControlURL := os.Getenv("FLOW_CONTROL_URL")
	if flowControlURL == "" {
		return errors.New("FLOW_CONTROL_URL is required")
	}

	operationURL := os.Getenv("OPERATION_URL")
	if operationURL == "" {
		return errors.New("OPERATION_URL is required")
	}

	observationWindow, err := time.ParseDuration(getenv("OBSERVATION_WINDOW", defaultObservationWindow.String()))
	if err != nil {
		return fmt.Errorf("read OBSERVATION_WINDOW: %w", err)
	}

	optimizeTimeout, err := time.ParseDuration(getenv("OPTIMIZE_TIMEOUT", defaultOptimizeTimeout.String()))
	if err != nil {
		return fmt.Errorf("read OPTIMIZE_TIMEOUT: %w", err)
	}

	observationCycleInterval, err := observationCycleIntervalFromEnv()
	if err != nil {
		return err
	}

	flowControlConfig, err := flowControlConfigFromEnv()
	if err != nil {
		return err
	}

	operationTimeout, err := time.ParseDuration(getenv("OPERATION_TIMEOUT", defaultOperationTimeout.String()))
	if err != nil {
		return fmt.Errorf("read OPERATION_TIMEOUT: %w", err)
	}

	holdPolicy, err := heartbeatLossHoldPolicy(heartbeatTimeout)
	if err != nil {
		return err
	}

	shutdownTracing, err := telemetry.Setup(ctx)
	if err != nil {
		return fmt.Errorf("setup tracing: %w", err)
	}

	meterProvider, shutdownMetrics, err := telemetry.SetupMetrics(ctx)
	if err != nil {
		return fmt.Errorf("setup metrics: %w", err)
	}
	defer shutdownTelemetryWithTimeout(shutdownTracing, shutdownMetrics)

	if telemetry.Enabled() {
		slog.Info("tracing enabled", "service", telemetry.ServiceName())
	}

	db, err := dbinfra.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			slog.Error("close database failed", "error", err)
		}
	}()

	publisher, err := newGuestStatusPublisher(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := publisher.Close(); err != nil {
			slog.Error("close guest status publisher failed", "error", err)
		}
	}()

	edgeDeviceRepository := dbinfra.NewPostgresEdgeDeviceRepository(db)
	holds := application.NewHeartbeatLossHolds(dbinfra.NewPostgresHeartbeatLossHoldRepository(db), holdPolicy)

	edgeDevices := application.NewEdgeDeviceService(
		edgeDeviceRepository,
		holds,
		application.EdgeDeviceConfig{
			HeartbeatTimeout: heartbeatTimeout,
			Now:              nil,
		},
	)

	measurementRepository := dbinfra.NewPostgresMeasurementRepository(db)
	snapshots := dbinfra.NewPostgresSnapshotRepository(db)
	observationSettings := dbinfra.NewPostgresObservationSettingsRepository(db)
	guestStatuses := dbinfra.NewPostgresGuestStatusRepository(db)
	routeDirections := dbinfra.NewPostgresRouteDirectionRepository(db)
	dangerFlags := dbinfra.NewPostgresDangerFlagRepository(db)
	routeFlowBaselines := dbinfra.NewPostgresRouteFlowBaselineRepository(db)
	routeRestrictions := dbinfra.NewPostgresRouteRestrictionRepository(db)

	cycleMetrics, err := application.NewCycleMetrics(meterProvider)
	if err != nil {
		return err
	}

	graphs := connectinfra.NewGraphSupplyClient(
		&http.Client{Transport: nil, CheckRedirect: nil, Jar: nil, Timeout: graphTimeout},
		graphAuthoringURL,
	)

	cycle := application.NewObservationCycle(
		graphs,
		connectinfra.NewFlowControlClient(flowControlURL, flowControlConfig),
		connectinfra.NewOperationClient(http.DefaultClient, operationURL),
		edgeDeviceRepository,
		holds,
		measurementRepository,
		snapshots,
		observationSettings,
		routeDirections,
		dangerFlags,
		routeFlowBaselines,
		routeRestrictions,
		guestStatuses,
		pubsubinfra.NewGuestStatusPublisher(publisher),
		application.ObservationCycleConfig{
			Window:           observationWindow,
			OptimizeTimeout:  optimizeTimeout,
			OperationTimeout: operationTimeout,
			Now:              nil,
			Metrics:          cycleMetrics,
		},
	)

	measurements := application.NewMeasurementIngestService(
		edgeDeviceRepository,
		measurementRepository,
		graphs,
		application.NewCoalescedObservationCycles(cycle, observationCycleInterval),
	)

	serviceRoutes, err := connectinfra.RoutesWithJWTSettings(
		jwtSettings,
		edgeDevices,
		measurements,
		application.NewStatusQueryService(snapshots, guestStatuses, dangerFlags, graphs, routeDirections, routeFlowBaselines, routeRestrictions),
		application.NewObservationSettingsService(observationSettings),
		application.NewRouteDirectionService(graphs, routeDirections),
		application.NewDangerFlagService(graphs, snapshots, dangerFlags, dangerFlagSnapshotMaxAgeCycles*observationCycleInterval, time.Now),
		application.NewRouteRestrictionService(graphs, routeRestrictions, time.Now),
	)
	if err != nil {
		return fmt.Errorf("build handler: %w", err)
	}

	handler := httpapi.NewHandler(
		httpapi.HealthRoutes(httpapi.ReadinessCheck{Name: "database", Check: db.PingContext}),
		serviceRoutes,
	)

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		// net/http reports its own failures (a broken connection, a panic in a
		// handler) through this logger, so it goes to the same structured
		// stream as everything else.
		ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelError),
	}

	serveErr := make(chan error, 1)

	go func() {
		slog.Info("server listening", "addr", addr)

		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err

			return
		}

		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
		slog.Info("server shutting down")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		return httpServer.Shutdown(shutdownCtx)
	}
}

func newGuestStatusPublisher(ctx context.Context) (message.Publisher, error) {
	natsURL := os.Getenv("NATS_URL")
	projectID := os.Getenv("PUBSUB_PROJECT_ID")

	switch {
	case natsURL != "" && projectID != "":
		return nil, errors.New("set only one of NATS_URL and PUBSUB_PROJECT_ID")
	case natsURL != "":
		maxAge, err := time.ParseDuration(getenv("NATS_STREAM_MAX_AGE", defaultStreamMaxAge.String()))
		if err != nil {
			return nil, fmt.Errorf("read NATS_STREAM_MAX_AGE: %w", err)
		}

		if maxAge <= 0 {
			return nil, fmt.Errorf("read NATS_STREAM_MAX_AGE: %s is not positive", maxAge)
		}

		return pubsubinfra.NewNATSPublisher(ctx, natsURL, maxAge)
	case projectID != "":
		return pubsubinfra.NewGooglePublisher(projectID)
	default:
		return nil, errors.New("NATS_URL or PUBSUB_PROJECT_ID is required")
	}
}

func flowControlConfigFromEnv() (connectinfra.FlowControlConfig, error) {
	config := connectinfra.DefaultFlowControlConfig()

	value := os.Getenv("FLOW_HIGH_STAGNATION_DURATION_MIN")
	if value == "" {
		return config, nil
	}

	minutes, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return connectinfra.FlowControlConfig{}, fmt.Errorf("read FLOW_HIGH_STAGNATION_DURATION_MIN: %w", err)
	}

	if math.IsNaN(minutes) || math.IsInf(minutes, 0) || minutes < 0 {
		return connectinfra.FlowControlConfig{}, fmt.Errorf("FLOW_HIGH_STAGNATION_DURATION_MIN must be a non-negative number, got %s", value)
	}

	config.HighStagnationDurationMin = minutes

	return config, nil
}

func observationCycleIntervalFromEnv() (time.Duration, error) {
	interval, err := time.ParseDuration(getenv("OBSERVATION_CYCLE_INTERVAL", defaultObservationCycleInterval.String()))
	if err != nil {
		return 0, fmt.Errorf("read OBSERVATION_CYCLE_INTERVAL: %w", err)
	}

	if interval <= 0 {
		return 0, fmt.Errorf("OBSERVATION_CYCLE_INTERVAL must be positive, got %s", interval)
	}

	return interval, nil
}

func heartbeatLossHoldPolicy(heartbeatTimeout time.Duration) (domain.HeartbeatLossHoldPolicy, error) {
	threshold, err := strconv.ParseFloat(getenv("HEARTBEAT_LOSS_HOLD_THRESHOLD", strconv.FormatFloat(defaultHoldThreshold, 'g', -1, 64)), 64)
	if err != nil {
		return domain.HeartbeatLossHoldPolicy{}, fmt.Errorf("read HEARTBEAT_LOSS_HOLD_THRESHOLD: %w", err)
	}

	if threshold <= 0 || threshold > 1 {
		return domain.HeartbeatLossHoldPolicy{}, fmt.Errorf("HEARTBEAT_LOSS_HOLD_THRESHOLD must be in (0, 1], got %v", threshold)
	}

	minDevices, err := strconv.Atoi(getenv("HEARTBEAT_LOSS_HOLD_MIN_DEVICES", strconv.Itoa(defaultHoldMinDevices)))
	if err != nil {
		return domain.HeartbeatLossHoldPolicy{}, fmt.Errorf("read HEARTBEAT_LOSS_HOLD_MIN_DEVICES: %w", err)
	}

	if minDevices < 1 {
		return domain.HeartbeatLossHoldPolicy{}, fmt.Errorf("HEARTBEAT_LOSS_HOLD_MIN_DEVICES must be positive, got %d", minDevices)
	}

	maxDuration, err := time.ParseDuration(getenv("HEARTBEAT_LOSS_HOLD_MAX_DURATION", defaultHoldMaxDuration.String()))
	if err != nil {
		return domain.HeartbeatLossHoldPolicy{}, fmt.Errorf("read HEARTBEAT_LOSS_HOLD_MAX_DURATION: %w", err)
	}

	if maxDuration <= 0 {
		return domain.HeartbeatLossHoldPolicy{}, fmt.Errorf("HEARTBEAT_LOSS_HOLD_MAX_DURATION must be positive, got %s", maxDuration)
	}

	return domain.HeartbeatLossHoldPolicy{
		HeartbeatTimeout: heartbeatTimeout,
		Threshold:        threshold,
		MinDevices:       minDevices,
		MaxDuration:      maxDuration,
	}, nil
}

// newLogger builds the process logger from the environment. It is the first
// thing run() does, so that everything the service reports afterwards is
// written in the structure Cloud Logging parses.
func newLogger() (*slog.Logger, error) {
	level, err := logging.ParseLevel(getenv("LOG_LEVEL", defaultLogLevel))
	if err != nil {
		return nil, fmt.Errorf("read LOG_LEVEL: %w", err)
	}

	return logging.NewLogger(os.Stdout, logging.Options{
		Level:     level,
		AddSource: false,
		// Without a project the log entries carry the bare trace ID, so Cloud
		// Logging cannot correlate them with the trace.
		ProjectID: os.Getenv("GOOGLE_CLOUD_PROJECT"),
	}), nil
}

// shutdownTelemetryWithTimeout flushes pending telemetry on a fresh context, because
// the run context is already cancelled once the process starts shutting down.
func shutdownTelemetryWithTimeout(shutdownTracing, shutdownMetrics telemetry.ShutdownFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	var wg sync.WaitGroup

	wg.Go(func() {
		if err := shutdownTracing(ctx); err != nil {
			slog.Error("shutdown tracing failed", "error", err)
		}
	})
	wg.Go(func() {
		if err := shutdownMetrics(ctx); err != nil {
			slog.Error("shutdown metrics failed", "error", err)
		}
	})
	wg.Wait()
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}

	return fallback
}
