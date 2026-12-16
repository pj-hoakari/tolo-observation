package connect

import (
	"testing"

	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
	"google.golang.org/protobuf/proto"
)

func TestObservationCycleSendsTheLastOptimizedResultAsThePreviousResult(t *testing.T) {
	const eventID = "9e5u170000000001"

	flow := newObservationFlow(t)
	report := reporterForEvent(t, flow, eventID)
	token := flow.token(t, eventID, "events.report")

	runCycle := func(t *testing.T, verdict flowv1.Verdict, result *flowv1.OptimizationResult) *flowv1.OptimizeRequest {
		t.Helper()

		flow.flow.respondWith(result, nil)
		flow.flow.judgeAs(verdict, nil)

		if err := report(token); err != nil {
			t.Fatalf("ReportMeasurements() error = %v", err)
		}

		requests, _ := flow.flow.received()

		return requests[len(requests)-1]
	}

	optimized := operationTestResult()
	optimized.RestrictionProposal = []*flowv1.RestrictionProposal{{
		EdgeId: "r1",
		Action: flowv1.RestrictionAction_RESTRICTION_ACTION_LIMIT,
	}}

	runCycle(t, flowv1.Verdict_VERDICT_SKIPPED_NO_TRIGGER, nil)

	beforeOptimized := runCycle(t, flowv1.Verdict_VERDICT_OPTIMIZED, optimized)
	if got := beforeOptimized.GetPreviousResult(); got != nil {
		t.Errorf("previous_result before any optimized cycle = %v, want none", got)
	}

	if got := beforeOptimized.GetDetectionState().GetConsecutiveSkipCount(); got != 1 {
		t.Errorf("detection_state.consecutive_skip_count before any optimized cycle = %d, want 1 from the skipped cycle", got)
	}

	runCycle(t, flowv1.Verdict_VERDICT_SKIPPED_COOLDOWN, nil)

	afterSkipped := runCycle(t, flowv1.Verdict_VERDICT_SKIPPED_COOLDOWN, nil)
	if got := afterSkipped.GetPreviousResult(); !proto.Equal(got, optimized) {
		t.Errorf("previous_result after a skipped cycle = %v, want the result of the last optimized cycle %v", got, optimized)
	}

	if got := afterSkipped.GetDetectionState().GetConsecutiveSkipCount(); got != 3 {
		t.Errorf("detection_state.consecutive_skip_count after a skipped cycle = %d, want 3 from the skipped cycle right before", got)
	}
}

func TestObservationCycleRetriesWithoutThePreviousResultWhenFlowControlRejectsTheRequest(t *testing.T) {
	const eventID = "9e5u170000000002"

	flow := newObservationFlow(t)
	report := reporterForEvent(t, flow, eventID)
	token := flow.token(t, eventID, "events.report")

	rejected := operationTestResult()
	rejected.RestrictionProposal = []*flowv1.RestrictionProposal{{EdgeId: "r1"}}

	flow.flow.judgeAs(flowv1.Verdict_VERDICT_OPTIMIZED, nil)
	flow.flow.respondWith(rejected, nil)

	if err := report(token); err != nil {
		t.Fatalf("ReportMeasurements() error = %v", err)
	}

	recovered := operationTestResult()
	flow.flow.respondWith(recovered, nil)
	flow.flow.rejectPreviousResult(true)

	if err := report(token); err != nil {
		t.Fatalf("ReportMeasurements() error = %v", err)
	}

	requests, _ := flow.flow.received()
	if len(requests) != 3 {
		t.Fatalf("Optimize calls = %d, want 3: the first cycle, then the rejected request and its retry", len(requests))
	}

	if got := requests[1].GetPreviousResult(); !proto.Equal(got, rejected) {
		t.Errorf("previous_result of the rejected request = %v, want %v", got, rejected)
	}

	if got := requests[2].GetPreviousResult(); got != nil {
		t.Errorf("previous_result of the retry = %v, want none", got)
	}

	flow.flow.rejectPreviousResult(false)

	if err := report(token); err != nil {
		t.Fatalf("ReportMeasurements() error = %v", err)
	}

	requests, _ = flow.flow.received()
	next := requests[len(requests)-1]

	if got := next.GetPreviousResult(); !proto.Equal(got, recovered) {
		t.Errorf("previous_result after the retry = %v, want the result the retry saved %v", got, recovered)
	}

	if got := next.GetDetectionState().GetConsecutiveSkipCount(); got != 3 {
		t.Errorf("detection_state.consecutive_skip_count after the retry = %d, want 3 from the saved retry", got)
	}
}
