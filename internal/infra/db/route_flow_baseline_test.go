package db

import (
	"context"
	"errors"
	"maps"
	"testing"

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
