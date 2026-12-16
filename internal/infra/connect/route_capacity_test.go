package connect

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
	dbinfra "github.com/pj-hoakari/tolo-observation/internal/infra/db"
)

const routeCapacityEventPublicID = "ca9ac17e00000001"

func addCapacityRoutes(graph *graphStub) {
	two := kernelv1.DirectionAttribute_DIRECTION_ATTRIBUTE_BOTH_WAYS
	one := kernelv1.DirectionAttribute_DIRECTION_ATTRIBUTE_ONE_WAY

	for _, route := range []*kernelv1.Route{
		{RouteId: "r-entered", FromPointId: "p3", ToPointId: "p4", Direction: two, DirectionChangeable: true, CapacityHint: proto.Float64(40)},
		{RouteId: "r-danger", FromPointId: "p3", ToPointId: "p4", Direction: two, DirectionChangeable: true},
		{RouteId: "r-history", FromPointId: "p3", ToPointId: "p4", Direction: two, DirectionChangeable: true},
		{RouteId: "r-unknown", FromPointId: "p3", ToPointId: "p4", Direction: two, DirectionChangeable: true},
		{RouteId: "r-fixed", FromPointId: "p3", ToPointId: "p4", Direction: two, CapacityHint: proto.Float64(40)},
		{RouteId: "r-one-way", FromPointId: "p3", ToPointId: "p4", Direction: one, DirectionChangeable: true, CapacityHint: proto.Float64(40)},
	} {
		graph.addRoute(route)
	}
}

func TestObservationCycleSendsTheResolvedCapacityOfDirectionChangeableRoutes(t *testing.T) {
	flow := newObservationFlow(t)
	ctx := t.Context()
	snapshots := dbinfra.NewPostgresSnapshotRepository(testDB)
	flags := dbinfra.NewPostgresDangerFlagRepository(testDB)
	now := time.Now().UTC().Truncate(time.Microsecond)

	addCapacityRoutes(flow.graph)

	seed := func(windowEnd time.Time, flow float64) {
		t.Helper()

		stagnation := 1.0
		if err := snapshots.SaveSnapshot(ctx, testTenantPublicID, domain.Snapshot{
			ID:          fmt.Sprintf("seed-capacity-%d", windowEnd.UnixMicro()),
			EventID:     routeCapacityEventPublicID,
			WindowStart: windowEnd.Add(-time.Minute),
			WindowEnd:   windowEnd,
			RouteScores: []domain.RouteScore{{
				RouteID: "r-history", Forward: flow, Backward: 0, StagnationScore: &stagnation, Exhaustive: true,
			}},
		}); err != nil {
			t.Fatalf("SaveSnapshot: %v", err)
		}
	}

	for minutes := 300; minutes >= 60; minutes -= 30 {
		seed(now.Add(-time.Duration(minutes)*time.Minute), 6)
	}

	for i, recorded := range []*float64{proto.Float64(12), proto.Float64(8), proto.Float64(0), nil} {
		raisedAt := now.Add(-time.Duration(10-i) * time.Minute)
		target := domain.GraphAnchor{RouteID: "r-danger"}

		if err := flags.Raise(ctx, testTenantPublicID, routeCapacityEventPublicID, domain.DangerFlag{
			Target: target, RecordedCapacity: recorded, RaisedBy: "staff", RaisedAt: raisedAt,
		}); err != nil {
			t.Fatalf("Raise() error = %v", err)
		}

		if err := flags.Lower(ctx, testTenantPublicID, routeCapacityEventPublicID, target, "staff", raisedAt.Add(time.Second)); err != nil {
			t.Fatalf("Lower() error = %v", err)
		}
	}

	report := observeRoute(t, flow, routeCapacityEventPublicID, "r1")

	historyP90 := func(req *flowv1.OptimizeRequest) float64 {
		for _, stat := range req.GetHistoryDigest().GetArcStats() {
			if stat.GetEdgeId() == "r-history" && stat.FlowP90 != nil {
				return stat.GetFlowP90()
			}
		}

		t.Fatal("history digest has no flow_p90 for r-history")

		return 0
	}

	hints := func(req *flowv1.OptimizeRequest) map[string]string {
		got := map[string]string{}

		for _, edge := range req.GetGraph().GetEdges() {
			if edge.CapacityHint != nil {
				got[edge.GetEdgeId()] = fmt.Sprint(edge.GetCapacityHint())
			}
		}

		return got
	}

	first := report(t)
	frozenP90 := historyP90(first)

	want := map[string]string{
		"r-entered": "40",
		"r-danger":  "8",
		"r-history": fmt.Sprint(2 * frozenP90),
	}
	if got := hints(first); !maps.Equal(got, want) {
		t.Errorf("capacity hints = %v, want %v, none for non-changeable, one-way or unknown routes", got, want)
	}

	for minutes := 50; minutes >= 5; minutes -= 5 {
		seed(now.Add(-time.Duration(minutes)*time.Minute), 60)
	}

	second := report(t)
	if p90 := historyP90(second); p90 == frozenP90 {
		t.Fatalf("flow_p90 stayed %v after busier windows, want the digest to move so the freeze is tested", p90)
	}

	if got := hints(second); !maps.Equal(got, want) {
		t.Errorf("capacity hints after flow_p90 moved = %v, want the frozen %v", got, want)
	}
}

func TestObservationCycleDiscardsTheCapacityOfARouteWhoseSensorSetChanged(t *testing.T) {
	const eventID = "ca9ac17e00000002"

	flow := newObservationFlow(t)
	ctx := t.Context()
	snapshots := dbinfra.NewPostgresSnapshotRepository(testDB)
	flags := dbinfra.NewPostgresDangerFlagRepository(testDB)
	baselines := dbinfra.NewPostgresRouteFlowBaselineRepository(testDB)

	if err := snapshots.SaveSensorSets(ctx, eventID, []domain.SensorSet{{
		Anchor: domain.GraphAnchor{RouteID: "r1"}, ObservationPointIDs: []domain.ObservationPointID{"replaced-camera"},
	}}); err != nil {
		t.Fatalf("SaveSensorSets() error = %v", err)
	}

	if err := baselines.FreezeFlowP90s(ctx, testTenantPublicID, eventID, map[string]float64{"r1": 5, "r2": 7}); err != nil {
		t.Fatalf("FreezeFlowP90s() error = %v", err)
	}

	if err := flags.Raise(ctx, testTenantPublicID, eventID, domain.DangerFlag{
		Target: domain.GraphAnchor{RouteID: "r1"}, RecordedCapacity: proto.Float64(9), RaisedBy: "staff", RaisedAt: time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatalf("Raise() error = %v", err)
	}

	req := observeRoute(t, flow, eventID, "r1")(t)

	if !slices.ContainsFunc(req.GetEvents(), func(event *flowv1.Event) bool {
		return event.GetKind() == flowv1.EventKind_EVENT_KIND_SENSOR_SET_CHANGED && event.GetTargetId() == "edge:r1"
	}) {
		t.Fatalf("events = %v, want SENSOR_SET_CHANGED for r1", req.GetEvents())
	}

	if edge := sentDangerFlags(req)["edge:r1"]; !edge.raised || edge.capacity != nil {
		t.Errorf("edge r1 danger = %+v, want raised without the flow recorded under the replaced sensor set", edge)
	}

	if got, err := baselines.ListFlowP90s(ctx, eventID); err != nil || !maps.Equal(got, map[string]float64{"r2": 7}) {
		t.Errorf("frozen flow_p90 = %v, %v, want only r2, whose sensor set did not change", got, err)
	}
}
