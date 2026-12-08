package connect

import (
	"context"
	"sync"
	"testing"
	"time"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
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
