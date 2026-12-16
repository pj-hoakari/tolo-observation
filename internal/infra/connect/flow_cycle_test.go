package connect

import (
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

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

func TestFlowCycleMarksOnlyQueueEntriesAsQueued(t *testing.T) {
	cycle, err := newProtoFlowCycle(domain.OptimizationOutcome{
		Verdict:    "VERDICT_SKIPPED_COOLDOWN",
		ServerTime: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Diagnostics: []byte(`{
			"triggerEvidences": [
				{"source": "TRIGGER_EVIDENCE_SOURCE_SURGE", "occurredAt": "2026-12-01T08:58:00Z", "edgeId": "r1"},
				{"source": "TRIGGER_EVIDENCE_SOURCE_HIGH_STAGNATION", "occurredAt": "2026-12-01T08:58:00Z", "edgeId": "r2"},
				{"source": "TRIGGER_EVIDENCE_SOURCE_PUNCTURE", "occurredAt": "2026-12-01T08:58:00Z", "edgeId": "r3"},
				{"source": "TRIGGER_EVIDENCE_SOURCE_SURGE", "occurredAt": "2026-12-01T09:00:00Z", "edgeId": "r4", "metricValue": 12.5, "thresholdValue": 8},
				{"source": "TRIGGER_EVIDENCE_SOURCE_DANGER", "occurredAt": "2026-12-01T09:00:00Z", "nodeId": "p1"},
				{"source": "TRIGGER_EVIDENCE_SOURCE_QUEUE_EXPIRED", "occurredAt": "2026-12-01T09:00:00Z", "metricValue": 2},
				{"source": "TRIGGER_EVIDENCE_SOURCE_ONE_WAY_REVIEW", "occurredAt": "2026-12-01T09:00:00Z", "edgeId": "r5"}
			]
		}`),
	})
	if err != nil {
		t.Fatalf("newProtoFlowCycle() error = %v", err)
	}

	got := make([]bool, 0, len(cycle.GetTriggerEvidences()))
	for _, evidence := range cycle.GetTriggerEvidences() {
		got = append(got, evidence.GetQueued())
	}

	if want := []bool{true, true, true, false, false, false, false}; !slices.Equal(got, want) {
		t.Errorf("queued = %v, want %v: only surge, stagnation and puncture without an observed value", got, want)
	}
}

func TestFlowCycleTakesQueuedFromFlowControlWhenItIsSet(t *testing.T) {
	cycle, err := newProtoFlowCycle(domain.OptimizationOutcome{
		Verdict:    "VERDICT_SKIPPED_COOLDOWN",
		ServerTime: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Diagnostics: []byte(`{
			"triggerEvidences": [
				{"source": "TRIGGER_EVIDENCE_SOURCE_DANGER", "occurredAt": "2026-12-01T08:58:00Z", "nodeId": "p1", "queued": true},
				{"source": "TRIGGER_EVIDENCE_SOURCE_SURGE", "occurredAt": "2026-12-01T09:00:00Z", "edgeId": "r1", "queued": false}
			]
		}`),
	})
	if err != nil {
		t.Fatalf("newProtoFlowCycle() error = %v", err)
	}

	got := make([]bool, 0, len(cycle.GetTriggerEvidences()))
	for _, evidence := range cycle.GetTriggerEvidences() {
		got = append(got, evidence.GetQueued())
	}

	if want := []bool{true, false}; !slices.Equal(got, want) {
		t.Errorf("queued = %v, want %v from the flag flow-control set", got, want)
	}
}

func TestFlowCycleCarriesTheReproductionErrorOfTheDemandEstimate(t *testing.T) {
	tests := []struct {
		name     string
		feedback []byte
		want     *float64
	}{
		{name: "estimated", feedback: []byte(`{"forecastSummary": {"reproductionError": 0.77}}`), want: proto.Float64(0.77)},
		{name: "estimated exactly", feedback: []byte(`{"forecastSummary": {}}`), want: proto.Float64(0)},
		{name: "not estimated", feedback: []byte(`{"schemaVersion": "feedback/3"}`), want: nil},
		{name: "saved before feedback values were kept", feedback: nil, want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cycle, err := newProtoFlowCycle(domain.OptimizationOutcome{
				Verdict:        "VERDICT_OPTIMIZED",
				ServerTime:     time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
				FeedbackValues: tt.feedback,
			})
			if err != nil {
				t.Fatalf("newProtoFlowCycle() error = %v", err)
			}

			if got := cycle.ReproductionError; (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("reproduction error = %v, want %v", got, tt.want)
			}
		})
	}
}
