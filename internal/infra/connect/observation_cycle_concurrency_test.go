package connect

import (
	"context"
	"sync"
	"testing"
	"time"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
	"github.com/pj-hoakari/tolo-observation/internal/application"
)

func reporterForEvent(t *testing.T, flow observationFlow, eventID string) func(authorization string) error {
	t.Helper()

	ctx := context.Background()

	registered, err := flow.edgeDevices.RegisterEdgeDevice(authorized(ctx,
		flow.token(t, eventID, "events.manage"),
		&observationv1.RegisterEdgeDeviceRequest{EventId: eventID, Name: "gate-concurrent"},
	))
	if err != nil {
		t.Fatalf("RegisterEdgeDevice() error = %v", err)
	}

	deviceID := registered.GetDevice().GetEdgeDeviceId()
	corridor := addObservationPoints(t, ctx, flow, eventID, deviceID, "corridor")[0]
	flow.graph.mapTo(corridor, &kernelv1.GraphAnchor{Target: &kernelv1.GraphAnchor_RouteId{RouteId: "r1"}})

	var mu sync.Mutex

	next := flow.observedStart

	return func(authorization string) error {
		mu.Lock()
		windowStart := next
		next = next.Add(time.Second)
		mu.Unlock()

		_, err := flow.measurements.ReportMeasurements(authorized(ctx, authorization, &observationv1.ReportMeasurementsRequest{
			EventId:      eventID,
			EdgeDeviceId: deviceID,
			Measurements: []*observationv1.Measurement{edgeMeasurement(corridor, windowStart)},
		}))

		return err
	}
}

func TestOverlappingObservationCyclesKeepTheDetectionStateTheFirstOneSaved(t *testing.T) {
	const eventID = "0c0c1e0000000001"

	flow := newObservationFlow(t)
	flow.flow.respondWith(operationTestResult(), operationTestFeedback())
	report := reporterForEvent(t, flow, eventID)
	token := flow.token(t, eventID, "events.report")

	gate := make(chan chan struct{})
	flow.flow.holdCalls(gate)

	awaitOptimize := func(t *testing.T, done <-chan error) chan struct{} {
		t.Helper()

		select {
		case release := <-gate:
			return release
		case err := <-done:
			t.Fatalf("ReportMeasurements() returned before its cycle reached Optimize: %v", err)

			return nil
		}
	}

	first, second := make(chan error, 1), make(chan error, 1)

	go func() { first <- report(token) }()

	releaseFirst := awaitOptimize(t, first)

	go func() { second <- report(token) }()

	releaseSecond := awaitOptimize(t, second)

	flow.flow.holdCalls(nil)

	close(releaseFirst)

	errFirst := <-first

	close(releaseSecond)

	if errSecond := <-second; errFirst != nil || errSecond != nil {
		t.Fatalf("ReportMeasurements() errors = %v, %v, want both measurements accepted", errFirst, errSecond)
	}

	if err := report(token); err != nil {
		t.Fatalf("ReportMeasurements() error = %v", err)
	}

	requests, _ := flow.flow.received()
	if len(requests) != 3 {
		t.Fatalf("Optimize received %d requests, want 3", len(requests))
	}

	if got := requests[2].GetDetectionState().GetConsecutiveSkipCount(); got != 1 {
		t.Errorf("the next cycle sent the detection state of Optimize call %d, want call 1, whose cycle saved first", got)
	}

	if got := len(flow.operation.received("RequestProposalDelivery")); got != 2 {
		t.Errorf("RequestProposalDelivery received %d calls, want 2: the cycle that saved second delivers nothing", got)
	}
}

func waitForDeliveries(flow observationFlow, want int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for len(flow.operation.received("RequestProposalDelivery")) < want && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReportMeasurementsRespondsBeforeItsCycleFinishes(t *testing.T) {
	flow := newObservationFlowWithCycles(t, func(cycle application.ObservationCycleRunner) application.ObservationCycleRunner {
		return application.NewCoalescedObservationCycles(cycle, time.Minute)
	})
	flow.flow.respondWith(operationTestResult(), operationTestFeedback())

	gate := make(chan chan struct{})
	flow.flow.holdCalls(gate)

	authorization, _ := reportForOperation(t, flow, "0c0c1e0000000003")

	select {
	case release := <-gate:
		close(release)
	case <-time.After(5 * time.Second):
		t.Fatal("the cycle did not reach Optimize after ReportMeasurements() returned")
	}

	waitForDeliveries(flow, 1, 5*time.Second)

	deliveries := flow.operation.received("RequestProposalDelivery")
	if len(deliveries) != 1 || deliveries[0].authorization != authorization {
		t.Errorf("RequestProposalDelivery calls = %+v, want one with the token that reported the measurements", deliveries)
	}
}

func TestCoalescedObservationCyclesEvaluateTheNewestReportWithItsToken(t *testing.T) {
	const (
		eventID  = "0c0c1e0000000002"
		interval = 2 * time.Second
	)

	flow := newObservationFlowWithCycles(t, func(cycle application.ObservationCycleRunner) application.ObservationCycleRunner {
		return application.NewCoalescedObservationCycles(cycle, interval)
	})
	flow.flow.respondWith(operationTestResult(), operationTestFeedback())
	report := reporterForEvent(t, flow, eventID)

	tokens := make([]string, 4)
	for i := range tokens {
		tokens[i] = flow.token(t, eventID, "events.report")
	}

	if tokens[0] == tokens[len(tokens)-1] {
		t.Fatal("minted the same token twice, so the token a cycle forwards cannot tell the reports apart")
	}

	for _, token := range tokens {
		if err := report(token); err != nil {
			t.Fatalf("ReportMeasurements() error = %v", err)
		}
	}

	waitForDeliveries(flow, 1, 5*time.Second)

	if requests, _ := flow.flow.received(); len(requests) != 1 {
		t.Fatalf("Optimize received %d requests right after %d reports, want 1", len(requests), len(tokens))
	}

	waitForDeliveries(flow, 2, interval+5*time.Second)

	time.Sleep(interval)

	if requests, _ := flow.flow.received(); len(requests) != 2 {
		t.Fatalf("Optimize received %d requests, want 2: the first report's cycle and one trailing cycle", len(requests))
	}

	deliveries := flow.operation.received("RequestProposalDelivery")
	if len(deliveries) != 2 {
		t.Fatalf("RequestProposalDelivery received %d calls, want 2", len(deliveries))
	}

	newest := tokens[len(tokens)-1]

	if deliveries[0].authorization != tokens[0] || deliveries[1].authorization != newest {
		t.Errorf("RequestProposalDelivery Authorization = %q, %q, want the first report's token, then the newest report's",
			deliveries[0].authorization, deliveries[1].authorization)
	}

	flow.graph.mu.Lock()
	graphAuthorization := flow.graph.authorizations[len(flow.graph.authorizations)-1]
	flow.graph.mu.Unlock()

	if graphAuthorization != newest {
		t.Errorf("trailing cycle called GraphSupply with Authorization %q, want the newest report's token", graphAuthorization)
	}
}
