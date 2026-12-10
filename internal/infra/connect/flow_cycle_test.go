package connect

import (
	"testing"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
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
