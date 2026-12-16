package connect

import (
	"context"
	"testing"
	"time"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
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

func TestObservationCycleDropsThePreviousResultComputedBeforeASensorSetChange(t *testing.T) {
	const eventID = "9e5u170000000003"

	flow := newObservationFlow(t)
	ctx := context.Background()

	registered, err := flow.edgeDevices.RegisterEdgeDevice(authorized(ctx,
		flow.token(t, eventID, "events.manage"),
		&observationv1.RegisterEdgeDeviceRequest{EventId: eventID, Name: "gate-1"},
	))
	if err != nil {
		t.Fatalf("RegisterEdgeDevice() error = %v", err)
	}

	deviceID := registered.GetDevice().GetEdgeDeviceId()
	points := addObservationPoints(t, ctx, flow, eventID, deviceID, "corridor", "aisle")
	corridor, aisle := points[0], points[1]
	r1 := &kernelv1.GraphAnchor{Target: &kernelv1.GraphAnchor_RouteId{RouteId: "r1"}}

	flow.graph.mapTo(corridor, r1)

	reportToken := flow.token(t, eventID, "events.report")

	runCycle := func(t *testing.T, verdict flowv1.Verdict, result *flowv1.OptimizationResult) *flowv1.OptimizeRequest {
		t.Helper()

		flow.flow.respondWith(result, nil)
		flow.flow.judgeAs(verdict, nil)

		windowStart := time.Now().Add(-time.Minute)
		if _, err := flow.measurements.ReportMeasurements(authorized(ctx, reportToken, &observationv1.ReportMeasurementsRequest{
			EventId:      eventID,
			EdgeDeviceId: deviceID,
			Measurements: []*observationv1.Measurement{
				edgeMeasurement(corridor, windowStart),
				edgeMeasurement(aisle, windowStart),
			},
		})); err != nil {
			t.Fatalf("ReportMeasurements() error = %v", err)
		}

		requests, _ := flow.flow.received()

		return requests[len(requests)-1]
	}

	beforeChange := operationTestResult()
	runCycle(t, flowv1.Verdict_VERDICT_OPTIMIZED, beforeChange)

	if got := runCycle(t, flowv1.Verdict_VERDICT_SKIPPED_NO_TRIGGER, nil).GetPreviousResult(); !proto.Equal(got, beforeChange) {
		t.Fatalf("previous_result before the change = %v, want %v", got, beforeChange)
	}

	flow.graph.mapTo(aisle, r1)

	afterChange := operationTestResult()
	afterChange.RestrictionProposal = []*flowv1.RestrictionProposal{{EdgeId: "r1"}}

	changed := runCycle(t, flowv1.Verdict_VERDICT_OPTIMIZED, afterChange)
	if len(changed.GetEvents()) == 0 {
		t.Fatalf("events = none, want SENSOR_SET_CHANGED")
	}

	if got := changed.GetPreviousResult(); got != nil {
		t.Errorf("previous_result in the cycle that reports the change = %v, want none", got)
	}

	if got := runCycle(t, flowv1.Verdict_VERDICT_SKIPPED_NO_TRIGGER, nil).GetPreviousResult(); !proto.Equal(got, afterChange) {
		t.Errorf("previous_result after the cycle that reported the change = %v, want its result %v", got, afterChange)
	}
}

func TestObservationCycleDropsThePreviousResultComputedAgainstAnotherGraphRevision(t *testing.T) {
	const eventID = "9e5u170000000004"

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

	beforeRepublish := operationTestResult()
	runCycle(t, flowv1.Verdict_VERDICT_OPTIMIZED, beforeRepublish)

	if got := runCycle(t, flowv1.Verdict_VERDICT_SKIPPED_NO_TRIGGER, nil).GetPreviousResult(); !proto.Equal(got, beforeRepublish) {
		t.Fatalf("previous_result under the same revision = %v, want %v", got, beforeRepublish)
	}

	flow.graph.publish("rev-2")

	afterRepublish := operationTestResult()
	afterRepublish.RestrictionProposal = []*flowv1.RestrictionProposal{{EdgeId: "r1"}}

	if got := runCycle(t, flowv1.Verdict_VERDICT_OPTIMIZED, afterRepublish).GetPreviousResult(); got != nil {
		t.Errorf("previous_result after a republish = %v, want none", got)
	}

	if got := runCycle(t, flowv1.Verdict_VERDICT_SKIPPED_NO_TRIGGER, nil).GetPreviousResult(); !proto.Equal(got, afterRepublish) {
		t.Errorf("previous_result after an optimized cycle under the new revision = %v, want its result %v", got, afterRepublish)
	}
}
