package db

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

func TestRouteFlowBaselineKeepsTheFirstValuePerEvent(t *testing.T) {
	ctx := withTenant(context.Background(), "tenant-flow-baseline")
	repo := NewPostgresRouteFlowBaselineRepository(testDB)

	steps := []struct {
		eventID  string
		flowP90s map[string]float64
	}{
		{"event-flow-baseline-a", map[string]float64{"r1": 10}},
		{"event-flow-baseline-a", map[string]float64{"r1": 30, "r2": 20}},
		{"event-flow-baseline-b", map[string]float64{"r1": 50}},
	}

	for _, step := range steps {
		if err := repo.FreezeFlowP90s(ctx, "tenant-flow-baseline", step.eventID, step.flowP90s); err != nil {
			t.Fatalf("FreezeFlowP90s(%s, %v) error = %v", step.eventID, step.flowP90s, err)
		}
	}

	for eventID, want := range map[string]map[string]float64{
		"event-flow-baseline-a": {"r1": 10, "r2": 20},
		"event-flow-baseline-b": {"r1": 50},
	} {
		got, err := repo.ListFlowP90s(ctx, eventID)
		if err != nil || !maps.Equal(got, want) {
			t.Errorf("ListFlowP90s(%s) = %v, %v, want %v", eventID, got, err, want)
		}
	}

	if _, err := repo.ListFlowP90s(withTenant(ctx, "tenant-flow-baseline-other"), "event-flow-baseline-a"); !errors.Is(err, tenantctx.ErrMismatch) {
		t.Errorf("ListFlowP90s(other tenant) error = %v, want %v", err, tenantctx.ErrMismatch)
	}
}

func TestRouteQueuedThroughputsAreListedInOrderAndDiscardedWithTheBaseline(t *testing.T) {
	ctx := withTenant(context.Background(), "tenant-queued-throughput")
	repo := NewPostgresRouteFlowBaselineRepository(testDB)
	start := time.Date(2027, 1, 25, 10, 0, 0, 0, time.UTC)

	for i, samples := range []map[string]float64{
		{"r1": 12, "r2": 4},
		{"r1": 10},
		{"r1": 14},
	} {
		if err := repo.AddQueuedThroughputs(ctx, "tenant-queued-throughput", "event-queued-a", start.Add(time.Duration(i)*time.Minute), samples); err != nil {
			t.Fatalf("AddQueuedThroughputs(%d) error = %v", i, err)
		}
	}

	// 同じ時刻の標本は 1 つだけ記録する
	if err := repo.AddQueuedThroughputs(ctx, "tenant-queued-throughput", "event-queued-a", start, map[string]float64{"r1": 99}); err != nil {
		t.Fatalf("AddQueuedThroughputs(duplicate) error = %v", err)
	}

	got, err := repo.ListQueuedThroughputs(ctx, "event-queued-a")
	if err != nil || !slices.Equal(got["r1"], []float64{12, 10, 14}) || !slices.Equal(got["r2"], []float64{4}) {
		t.Fatalf("ListQueuedThroughputs() = %v, %v, want r1 [12 10 14] and r2 [4]", got, err)
	}

	if err := repo.Discard(ctx, "tenant-queued-throughput", "event-queued-a", "r1"); err != nil {
		t.Fatalf("Discard() error = %v", err)
	}

	got, err = repo.ListQueuedThroughputs(ctx, "event-queued-a")
	if err != nil || len(got) != 1 || !slices.Equal(got["r2"], []float64{4}) {
		t.Errorf("ListQueuedThroughputs() after Discard(r1) = %v, %v, want only r2", got, err)
	}

	if _, err := repo.ListQueuedThroughputs(withTenant(ctx, "tenant-queued-throughput-other"), "event-queued-a"); !errors.Is(err, tenantctx.ErrMismatch) {
		t.Errorf("ListQueuedThroughputs(other tenant) error = %v, want %v", err, tenantctx.ErrMismatch)
	}
}
