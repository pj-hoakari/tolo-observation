package telemetry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/logging"
	"github.com/pj-hoakari/tolo-observation/internal/telemetry"
	"go.opentelemetry.io/otel"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestSetupWithoutEndpointKeepsTracingNoop(t *testing.T) {
	clearOTLPEndpoints(t)

	shutdown, err := telemetry.Setup(context.Background())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	if telemetry.Enabled() {
		t.Error("Enabled() = true, want false without an OTLP endpoint")
	}

	if _, ok := otel.GetTracerProvider().(noop.TracerProvider); !ok {
		t.Errorf("tracer provider = %T, want noop.TracerProvider", otel.GetTracerProvider())
	}

	if fields := otel.GetTextMapPropagator().Fields(); !slices.Contains(fields, "traceparent") {
		t.Errorf("propagator fields = %v, want to contain %q", fields, "traceparent")
	}

	if err := shutdown(context.Background()); err != nil {
		t.Errorf("shutdown() error = %v", err)
	}
}

func TestSetupWithEndpointInstallsSDKProvider(t *testing.T) {
	clearOTLPEndpoints(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318")

	shutdown, err := telemetry.Setup(context.Background())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// No span is recorded in this test, so shutting down must not try to
		// reach the (absent) collector.
		if err := shutdown(ctx); err != nil {
			t.Errorf("shutdown() error = %v", err)
		}

		otel.SetTracerProvider(noop.NewTracerProvider())
	})

	if !telemetry.Enabled() {
		t.Error("Enabled() = false, want true with an OTLP endpoint")
	}

	if _, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider); !ok {
		t.Errorf("tracer provider = %T, want *sdktrace.TracerProvider", otel.GetTracerProvider())
	}
}

// TestSetupReportsInternalErrorsThroughSlog checks that what the tracing
// pipeline says about itself becomes a log record rather than a line on stderr.
// It installs the process-wide default logger, so it must not run in parallel.
func TestSetupReportsInternalErrorsThroughSlog(t *testing.T) {
	clearOTLPEndpoints(t)

	var logs bytes.Buffer

	previous := slog.Default()

	slog.SetDefault(logging.NewLogger(&logs, logging.Options{Level: slog.LevelDebug, AddSource: false, ProjectID: ""}))
	t.Cleanup(func() { slog.SetDefault(previous) })

	shutdown, err := telemetry.Setup(context.Background())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	t.Cleanup(func() {
		if err := shutdown(context.Background()); err != nil {
			t.Errorf("shutdown() error = %v", err)
		}
	})

	otel.Handle(errors.New("boom"))

	var entry map[string]any

	if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &entry); err != nil {
		t.Fatalf("unmarshal %q: %v", logs.String(), err)
	}

	if got, want := entry["severity"], "ERROR"; got != want {
		t.Errorf("severity = %v, want %q", got, want)
	}

	if got, want := entry["message"], "opentelemetry error"; got != want {
		t.Errorf("message = %v, want %q", got, want)
	}

	if got, want := entry["error"], "boom"; got != want {
		t.Errorf("error = %v, want %q", got, want)
	}
}

func TestSetupMetricsWithoutEndpointIsNoop(t *testing.T) {
	clearOTLPEndpoints(t)

	provider, shutdown, err := telemetry.SetupMetrics(context.Background())
	if err != nil {
		t.Fatalf("SetupMetrics() error = %v", err)
	}

	if _, ok := provider.(metricnoop.MeterProvider); !ok {
		t.Errorf("meter provider = %T, want noop.MeterProvider", provider)
	}

	if err := shutdown(context.Background()); err != nil {
		t.Errorf("shutdown() error = %v", err)
	}
}

func TestSetupMetricsExportsRecordedValuesOnShutdown(t *testing.T) {
	clearOTLPEndpoints(t)

	exported := make(chan []byte, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/metrics", func(_ http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read export request: %v", err)
		}

		exported <- body
	})

	collector := httptest.NewServer(mux)
	t.Cleanup(collector.Close)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)

	provider, shutdown, err := telemetry.SetupMetrics(context.Background())
	if err != nil {
		t.Fatalf("SetupMetrics() error = %v", err)
	}

	histogram, err := provider.Meter("test").Float64Histogram("probe_seconds")
	if err != nil {
		t.Fatalf("Float64Histogram() error = %v", err)
	}

	histogram.Record(context.Background(), 1.5)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown() error = %v", err)
	}

	select {
	case body := <-exported:
		if !bytes.Contains(body, []byte("probe_seconds")) {
			t.Errorf("exported metrics %q do not contain probe_seconds", body)
		}
	default:
		t.Error("shutdown() returned without exporting the recorded value")
	}
}

func TestSignalEndpointsEnableOnlyTheirOwnSignal(t *testing.T) {
	tests := []struct {
		endpoint    string
		wantTraces  bool
		wantMetrics bool
	}{
		{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", true, false},
		{"OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", false, true},
	}

	for _, tt := range tests {
		t.Run(tt.endpoint, func(t *testing.T) {
			clearOTLPEndpoints(t)

			collector := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			t.Cleanup(collector.Close)
			t.Setenv(tt.endpoint, collector.URL)

			shutdownTracing, err := telemetry.Setup(context.Background())
			if err != nil {
				t.Fatalf("Setup() error = %v", err)
			}

			provider, shutdownMetrics, err := telemetry.SetupMetrics(context.Background())
			if err != nil {
				t.Fatalf("SetupMetrics() error = %v", err)
			}

			t.Cleanup(func() {
				if err := errors.Join(shutdownTracing(context.Background()), shutdownMetrics(context.Background())); err != nil {
					t.Errorf("shutdown error = %v", err)
				}

				otel.SetTracerProvider(noop.NewTracerProvider())
			})

			if _, got := otel.GetTracerProvider().(*sdktrace.TracerProvider); got != tt.wantTraces || telemetry.Enabled() != tt.wantTraces {
				t.Errorf("tracer provider = %T, Enabled() = %t, want traces exported = %t", otel.GetTracerProvider(), telemetry.Enabled(), tt.wantTraces)
			}

			if _, got := provider.(*sdkmetric.MeterProvider); got != tt.wantMetrics {
				t.Errorf("meter provider = %T, want metrics exported = %t", provider, tt.wantMetrics)
			}
		})
	}
}

func TestServiceName(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "")

	if got := telemetry.ServiceName(); got != telemetry.DefaultServiceName {
		t.Errorf("ServiceName() = %q, want %q", got, telemetry.DefaultServiceName)
	}

	t.Setenv("OTEL_SERVICE_NAME", "custom-service")

	if got := telemetry.ServiceName(); got != "custom-service" {
		t.Errorf("ServiceName() = %q, want %q", got, "custom-service")
	}
}

func clearOTLPEndpoints(t *testing.T) {
	t.Helper()

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "")
}
