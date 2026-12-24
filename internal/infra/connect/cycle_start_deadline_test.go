package connect

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	internaljwt "github.com/pj-hoakari/internal-jwt-handling"
	"github.com/pj-hoakari/tolo-observation/internal/application"
	dbinfra "github.com/pj-hoakari/tolo-observation/internal/infra/db"
)

type cycleRunnerFunc func(ctx context.Context, tenantPublicID, eventID string, receivedAt time.Time) error

func (f cycleRunnerFunc) Run(ctx context.Context, tenantPublicID, eventID string, receivedAt time.Time) error {
	return f(ctx, tenantPublicID, eventID, receivedAt)
}

func (f observationFlow) cyclesAbortedPastStartDeadline(t *testing.T) int64 {
	t.Helper()

	var collected metricdata.ResourceMetrics

	if err := f.metrics.Collect(context.Background(), &collected); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}

	var aborted int64

	for _, scope := range collected.ScopeMetrics {
		for _, recorded := range scope.Metrics {
			if sum, ok := recorded.Data.(metricdata.Sum[int64]); ok && recorded.Name == pastStartDeadlineMetric {
				for _, point := range sum.DataPoints {
					aborted += point.Value
				}
			}
		}
	}

	return aborted
}

func TestObservationCycleStartsNoDownstreamCallOnceItsTokenExpired(t *testing.T) {
	const remaining = time.Second

	tests := map[string]struct {
		eventID     string
		remaining   time.Duration
		stalled     string
		wantCalls   []string
		wantOutcome bool
	}{
		"before the cycle": {
			eventID: "0dead11e00000001", remaining: 0, stalled: "",
			wantCalls: nil, wantOutcome: false,
		},
		"during GetCurrentRevision": {
			eventID: "0dead11e00000002", remaining: remaining, stalled: "GetCurrentRevision",
			wantCalls: []string{"GetCurrentRevision"}, wantOutcome: false,
		},
		"during GetObservationPointMappings": {
			eventID: "0dead11e00000003", remaining: remaining, stalled: "GetObservationPointMappings",
			wantCalls: []string{"GetCurrentRevision", "GetObservationPointMappings"}, wantOutcome: false,
		},
		"during GetQrLocations": {
			eventID: "0dead11e00000004", remaining: remaining, stalled: "GetQrLocations",
			wantCalls: []string{"GetCurrentRevision", "GetObservationPointMappings", "GetQrLocations"}, wantOutcome: false,
		},
		"during Optimize": {
			eventID: "0dead11e00000005", remaining: remaining, stalled: "Optimize",
			wantCalls: []string{"GetCurrentRevision", "GetObservationPointMappings", "GetQrLocations", "Optimize"}, wantOutcome: true,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var cycleErr error

			flow := newObservationFlowWithCycles(t, func(cycle application.ObservationCycleRunner) application.ObservationCycleRunner {
				return cycleRunnerFunc(func(ctx context.Context, tenantPublicID, eventID string, receivedAt time.Time) error {
					claims, _ := internaljwt.ClaimsFromContext(ctx)
					claims.ExpiresAt = &jwt.NumericDate{Time: time.Now().Add(tt.remaining)}
					cycleErr = cycle.Run(internaljwt.ContextWithClaims(ctx, claims), tenantPublicID, eventID, receivedAt)

					return cycleErr
				})
			})
			flow.flow.respondWith(operationTestResult(), operationTestFeedback())
			flow.graph.stalls = map[string]time.Duration{tt.stalled: remaining}

			if tt.stalled == "Optimize" {
				gate := make(chan chan struct{}, 1)
				flow.flow.holdCalls(gate)

				go func() {
					release := <-gate

					time.Sleep(remaining)
					close(release)
				}()
			}

			reportForOperation(t, flow, tt.eventID)

			if !errors.Is(cycleErr, application.ErrStartDeadlinePassed) {
				t.Errorf("cycle error = %v, want ErrStartDeadlinePassed", cycleErr)
			}

			flow.graph.mu.Lock()
			calls := slices.Clone(flow.graph.received)
			flow.graph.mu.Unlock()

			requests, _ := flow.flow.received()
			for range requests {
				calls = append(calls, "Optimize")
			}

			for _, procedure := range []string{"RequestProposalDelivery", "RecordFeedbackValues"} {
				for range flow.operation.received(procedure) {
					calls = append(calls, procedure)
				}
			}

			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("downstream calls = %v, want %v", calls, tt.wantCalls)
			}

			if _, err := dbinfra.NewPostgresSnapshotRepository(testDB).LatestOptimizationOutcome(context.Background(), tt.eventID); (err == nil) != tt.wantOutcome {
				t.Errorf("LatestOptimizationOutcome() error = %v, want a saved outcome: %t", err, tt.wantOutcome)
			}

			if got := flow.cyclesAbortedPastStartDeadline(t); got != 1 {
				t.Errorf("%s = %d, want 1", pastStartDeadlineMetric, got)
			}

			if samples := flow.cycleSamples(t); len(samples) != 0 {
				t.Errorf("recorded durations %v, want none for an aborted cycle", samples)
			}
		})
	}
}
