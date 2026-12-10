package connect

import (
	"slices"
	"testing"
	"time"

	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
)

func TestFlowCycleReadsDiagnosticsSavedByAnOlderFlowControl(t *testing.T) {
	cycle, err := newProtoFlowCycle(domain.OptimizationOutcome{
		Verdict:    "VERDICT_OPTIMIZED",
		ServerTime: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Diagnostics: []byte(`{
			"degradedShortTenant": true,
			"triggerEvidences": [
				{"source": "TRIGGER_EVIDENCE_SOURCE_QUEUE_SCORE", "occurredAt": "2026-12-01T09:00:00Z"},
				{"source": "TRIGGER_EVIDENCE_SOURCE_SURGE", "occurredAt": "2026-12-01T09:00:00Z", "edgeId": "r1", "metricValue": 3}
			]
		}`),
	})
	if err != nil {
		t.Fatalf("newProtoFlowCycle() error = %v, want diagnostics with removed names to decode", err)
	}

	got := cycle.GetTriggerEvidences()
	if len(got) != 2 || got[1].GetRouteId() != "r1" ||
		got[1].GetSource() != observationv1.FlowTriggerEvidenceSource_FLOW_TRIGGER_EVIDENCE_SOURCE_SURGE {
		t.Errorf("trigger evidences = %v, want the surge on r1 kept next to the dropped queue score", got)
	}
}

func TestFlowCycleNamesFallbackTargetsByPointAndRouteIDs(t *testing.T) {
	cycle, err := newProtoFlowCycle(domain.OptimizationOutcome{
		Verdict:    "VERDICT_OPTIMIZED",
		ServerTime: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Diagnostics: []byte(`{
			"fallbacksApplied": [
				{"kind": "FALLBACK_KIND_DEFAULT_ETA_USED", "affectedTargets": ["r1", "edge:r2", "node:p1", "edge:", "node:", ""]}
			]
		}`),
	})
	if err != nil {
		t.Fatalf("newProtoFlowCycle() error = %v", err)
	}

	fallback := cycle.GetFallbacks()[0]
	if got, want := fallback.GetAffectedRouteIds(), []string{"r1", "r2"}; !slices.Equal(got, want) {
		t.Errorf("affected route ids = %v, want %v from bare and edge-prefixed keys", got, want)
	}

	if got, want := fallback.GetAffectedPointIds(), []string{"p1"}; !slices.Equal(got, want) {
		t.Errorf("affected point ids = %v, want %v from the node-prefixed key", got, want)
	}
}
