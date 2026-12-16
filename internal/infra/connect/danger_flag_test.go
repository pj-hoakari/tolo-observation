package connect

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	connectrpc "connectrpc.com/connect/v2"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
	dbinfra "github.com/pj-hoakari/tolo-observation/internal/infra/db"
)

const dangerFlagEventPublicID = "da9e7f1a90000001"

type routeReporter func(t *testing.T) *flowv1.OptimizeRequest

func observeRoute(t *testing.T, flow observationFlow, eventID, routeID string) routeReporter {
	t.Helper()

	ctx := t.Context()

	registered, err := flow.edgeDevices.RegisterEdgeDevice(authorized(ctx,
		flow.token(t, eventID, "events.manage"),
		&observationv1.RegisterEdgeDeviceRequest{EventId: eventID, Name: "corridor-" + routeID},
	))
	if err != nil {
		t.Fatalf("RegisterEdgeDevice() error = %v", err)
	}

	deviceID := registered.GetDevice().GetEdgeDeviceId()
	pointID := addObservationPoints(t, ctx, flow, eventID, deviceID, "corridor")[0]
	flow.graph.mapTo(pointID, &kernelv1.GraphAnchor{Target: &kernelv1.GraphAnchor_RouteId{RouteId: routeID}})

	reports := 0

	return func(t *testing.T) *flowv1.OptimizeRequest {
		t.Helper()

		reports++

		if _, err := flow.measurements.ReportMeasurements(authorized(ctx, flow.token(t, eventID, "events.report"),
			&observationv1.ReportMeasurementsRequest{
				EventId:      eventID,
				EdgeDeviceId: deviceID,
				Measurements: []*observationv1.Measurement{edgeMeasurement(pointID, flow.observedStart.Add(time.Duration(reports)*time.Second))},
			})); err != nil {
			t.Fatalf("ReportMeasurements() error = %v", err)
		}

		requests, _ := flow.flow.received()
		if len(requests) == 0 {
			t.Fatal("Optimize received no request")
		}

		return requests[len(requests)-1]
	}
}

type sentDanger struct {
	raised   bool
	capacity *float64
}

func sentDangerFlags(req *flowv1.OptimizeRequest) map[string]sentDanger {
	sent := map[string]sentDanger{}

	for _, node := range req.GetGraph().GetNodes() {
		if node.GetDangerFlag() || node.DangerCapacity != nil {
			sent["node:"+node.GetNodeId()] = sentDanger{node.GetDangerFlag(), node.DangerCapacity}
		}
	}

	for _, edge := range req.GetGraph().GetEdges() {
		if edge.GetDangerFlag() || edge.DangerFlowCapacity != nil {
			sent["edge:"+edge.GetEdgeId()] = sentDanger{edge.GetDangerFlag(), edge.DangerFlowCapacity}
		}
	}

	return sent
}

func sentDangerEvents(req *flowv1.OptimizeRequest) []string {
	var events []string

	for _, event := range req.GetEvents() {
		if event.GetKind() == flowv1.EventKind_EVENT_KIND_DANGER_FLAG_UP || event.GetKind() == flowv1.EventKind_EVENT_KIND_DANGER_FLAG_DOWN {
			events = append(events, event.GetKind().String()+" "+event.GetTargetId())
		}
	}

	return events
}

func combinedArcFlow(req *flowv1.OptimizeRequest, routeID string) float64 {
	var flow float64

	for _, arc := range req.GetObservations().GetArcFlows() {
		if arc.GetEdgeId() == routeID {
			flow += arc.GetFlowRate()
		}
	}

	return flow
}

func TestToggleDangerFlag(t *testing.T) {
	flow := newObservationFlow(t)
	ctx := t.Context()
	token := flow.token(t, dangerFlagEventPublicID, "events.operate")
	report := observeRoute(t, flow, dangerFlagEventPublicID, "r1")

	toggle := func(t *testing.T, token string, target *kernelv1.DangerFlag) error {
		t.Helper()

		_, err := flow.interventions.ToggleDangerFlag(authorized(ctx, token, &observationv1.ToggleDangerFlagRequest{
			EventId: dangerFlagEventPublicID, Flag: target,
		}))

		return err
	}

	route := func(active bool) *kernelv1.DangerFlag {
		return &kernelv1.DangerFlag{Target: &kernelv1.DangerFlag_RouteId{RouteId: "r1"}, Active: active}
	}

	point := func(active bool) *kernelv1.DangerFlag {
		return &kernelv1.DangerFlag{Target: &kernelv1.DangerFlag_PointId{PointId: "p2"}, Active: active}
	}

	overviewTargets := func(t *testing.T) []string {
		t.Helper()

		res, err := flow.statusQueries.GetEventOverview(authorized(ctx, flow.token(t, dangerFlagEventPublicID, "events.read"),
			&observationv1.GetEventOverviewRequest{EventId: dangerFlagEventPublicID}))
		if err != nil {
			t.Fatalf("GetEventOverview() error = %v", err)
		}

		var targets []string

		for _, flag := range res.GetOverview().GetDangerFlags() {
			if !flag.GetActive() || flag.GetOperatedAt() == nil {
				t.Errorf("overview danger flag %v, want active with the raise time", flag)
			}

			targets = append(targets, flag.GetPointId()+flag.GetRouteId())
		}

		slices.Sort(targets)

		return targets
	}

	before := report(t)
	recordedFlow := combinedArcFlow(before, "r1")

	if recordedFlow <= 0 {
		t.Fatalf("r1 flow before the raise = %v, want a positive observed flow", recordedFlow)
	}

	if got := sentDangerFlags(before); len(got) != 0 {
		t.Errorf("danger flags before any raise = %v, want none", got)
	}

	t.Run("a raise is sent once with the flow observed when it was raised", func(t *testing.T) {
		for _, flag := range []*kernelv1.DangerFlag{route(true), point(true), route(true)} {
			if err := toggle(t, token, flag); err != nil {
				t.Fatalf("ToggleDangerFlag(%v) error = %v", flag, err)
			}
		}

		if got, want := overviewTargets(t), []string{"p2", "r1"}; !slices.Equal(got, want) {
			t.Errorf("overview danger flags = %v, want %v", got, want)
		}

		req := report(t)

		got := sentDangerFlags(req)
		if edge := got["edge:r1"]; !edge.raised || edge.capacity == nil || *edge.capacity != recordedFlow {
			t.Errorf("edge r1 danger = %+v, want raised with danger_flow_capacity %v", edge, recordedFlow)
		}

		if node := got["node:p2"]; !node.raised || node.capacity != nil {
			t.Errorf("node p2 danger = %+v, want raised without a capacity because p2 has no observation", node)
		}

		want := []string{"EVENT_KIND_DANGER_FLAG_UP edge:r1", "EVENT_KIND_DANGER_FLAG_UP node:p2"}
		if events := sentDangerEvents(req); !slices.Equal(events, want) {
			t.Errorf("danger events = %v, want %v", events, want)
		}

		if events := sentDangerEvents(report(t)); len(events) != 0 {
			t.Errorf("danger events of the next cycle = %v, want none", events)
		}
	})

	t.Run("a lowering clears the capacity and is sent once", func(t *testing.T) {
		for _, flag := range []*kernelv1.DangerFlag{route(false), route(false)} {
			if err := toggle(t, token, flag); err != nil {
				t.Fatalf("ToggleDangerFlag(%v) error = %v", flag, err)
			}
		}

		if got, want := overviewTargets(t), []string{"p2"}; !slices.Equal(got, want) {
			t.Errorf("overview danger flags = %v, want %v", got, want)
		}

		req := report(t)

		if _, sent := sentDangerFlags(req)["edge:r1"]; sent {
			t.Errorf("edge r1 danger = %+v, want lowered without a capacity", sentDangerFlags(req)["edge:r1"])
		}

		if !sentDangerFlags(req)["node:p2"].raised {
			t.Error("node p2 danger lowered, want it still raised")
		}

		want := []string{"EVENT_KIND_DANGER_FLAG_DOWN edge:r1"}
		if events := sentDangerEvents(req); !slices.Equal(events, want) {
			t.Errorf("danger events = %v, want %v", events, want)
		}
	})

	t.Run("rejects toggles it cannot apply", func(t *testing.T) {
		cases := []struct {
			name  string
			token string
			flag  *kernelv1.DangerFlag
			want  connectrpc.Code
		}{
			{"no target", token, &kernelv1.DangerFlag{Active: true}, connectrpc.CodeInvalidArgument},
			{"route outside the graph", token, &kernelv1.DangerFlag{Target: &kernelv1.DangerFlag_RouteId{RouteId: "r-missing"}, Active: true}, connectrpc.CodeNotFound},
			{"point outside the graph", token, &kernelv1.DangerFlag{Target: &kernelv1.DangerFlag_PointId{PointId: "p-missing"}, Active: true}, connectrpc.CodeNotFound},
			{"token for another event", flow.token(t, otherEventPublicID, "events.operate"), route(true), connectrpc.CodePermissionDenied},
			{"token without events.operate", flow.token(t, dangerFlagEventPublicID, "events.read"), route(true), connectrpc.CodePermissionDenied},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := connectrpc.CodeOf(toggle(t, tc.token, tc.flag)); got != tc.want {
					t.Errorf("code = %v, want %v", got, tc.want)
				}
			})
		}

		if got, want := overviewTargets(t), []string{"p2"}; !slices.Equal(got, want) {
			t.Errorf("overview danger flags after rejected toggles = %v, want %v", got, want)
		}
	})
}

func TestToggleDangerFlagLowersARaisedFlagWhoseTargetLeftTheGraph(t *testing.T) {
	const eventID = "da9e7f1a90000002"

	flow := newObservationFlow(t)
	ctx := t.Context()
	token := flow.token(t, eventID, "events.operate")

	toggle := func(routeID string, active bool) error {
		_, err := flow.interventions.ToggleDangerFlag(authorized(ctx, token, &observationv1.ToggleDangerFlagRequest{
			EventId: eventID, Flag: &kernelv1.DangerFlag{Target: &kernelv1.DangerFlag_RouteId{RouteId: routeID}, Active: active},
		}))

		return err
	}

	if err := toggle("r2", true); err != nil {
		t.Fatalf("raise r2 error = %v", err)
	}

	flow.graph.removeRoute("r2")

	if code := connectrpc.CodeOf(toggle("r2", true)); code != connectrpc.CodeNotFound {
		t.Errorf("raise r2 outside the graph code = %v, want %v", code, connectrpc.CodeNotFound)
	}

	if err := toggle("r2", false); err != nil {
		t.Errorf("lower raised r2 outside the graph error = %v, want it lowered", err)
	}

	if code := connectrpc.CodeOf(toggle("r2", false)); code != connectrpc.CodeNotFound {
		t.Errorf("lower r2 again outside the graph code = %v, want %v because no raised flag is left", code, connectrpc.CodeNotFound)
	}

	if err := toggle("r1", false); err != nil {
		t.Errorf("lower r1, in the graph and never raised, error = %v, want success", err)
	}

	res, err := flow.statusQueries.GetEventOverview(authorized(ctx, flow.token(t, eventID, "events.read"),
		&observationv1.GetEventOverviewRequest{EventId: eventID}))
	if err != nil {
		t.Fatalf("GetEventOverview() error = %v", err)
	}

	if flags := res.GetOverview().GetDangerFlags(); len(flags) != 0 {
		t.Errorf("overview danger flags = %v, want none after r2 was lowered", flags)
	}
}

func TestToggleDangerFlagRecordsOnlyAFreshValueTakenUnderTheCurrentSensorSet(t *testing.T) {
	ctx := t.Context()
	snapshots := dbinfra.NewPostgresSnapshotRepository(testDB)
	flags := dbinfra.NewPostgresDangerFlagRepository(testDB)
	now := time.Now().UTC().Truncate(time.Microsecond)
	people := 7.0

	cases := []struct {
		name          string
		eventID       string
		snapshotAge   time.Duration
		routeSetSince time.Duration
		want          map[string]string
	}{
		{"fresh snapshot", "da9e7f1a90000003", 10 * time.Second, 0, map[string]string{"r1": "5", "p2": "7"}},
		{"stale snapshot", "da9e7f1a90000004", 10 * time.Minute, 0, map[string]string{"r1": "none", "p2": "none"}},
		{"route sensor set changed after the snapshot", "da9e7f1a90000005", 10 * time.Second, 5 * time.Second, map[string]string{"r1": "none", "p2": "7"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flow := newObservationFlow(t)
			windowEnd := now.Add(-tc.snapshotAge)

			if err := snapshots.SaveSnapshot(ctx, testTenantPublicID, domain.Snapshot{
				ID:          "seed-danger-" + tc.eventID,
				EventID:     tc.eventID,
				WindowStart: windowEnd.Add(-time.Minute),
				WindowEnd:   windowEnd,
				RouteScores: []domain.RouteScore{{RouteID: "r1", Forward: 3, Backward: 2, Exhaustive: true}},
				PointScores: []domain.PointScore{{PointID: "p2", PeopleScore: &people, Exhaustive: true}},
			}); err != nil {
				t.Fatalf("SaveSnapshot() error = %v", err)
			}

			if tc.routeSetSince > 0 {
				if err := snapshots.SaveSensorSets(ctx, tc.eventID, []domain.SensorSet{{
					Anchor: domain.GraphAnchor{RouteID: "r1"}, ObservationPointIDs: []domain.ObservationPointID{"replaced-camera"},
					ChangedAt: windowEnd.Add(tc.routeSetSince),
				}}); err != nil {
					t.Fatalf("SaveSensorSets() error = %v", err)
				}
			}

			for _, flag := range []*kernelv1.DangerFlag{
				{Target: &kernelv1.DangerFlag_RouteId{RouteId: "r1"}, Active: true},
				{Target: &kernelv1.DangerFlag_PointId{PointId: "p2"}, Active: true},
			} {
				if _, err := flow.interventions.ToggleDangerFlag(authorized(ctx, flow.token(t, tc.eventID, "events.operate"),
					&observationv1.ToggleDangerFlagRequest{EventId: tc.eventID, Flag: flag})); err != nil {
					t.Fatalf("ToggleDangerFlag(%v) error = %v", flag, err)
				}
			}

			raised, err := flags.ListByEvent(ctx, tc.eventID)
			if err != nil {
				t.Fatalf("ListByEvent() error = %v", err)
			}

			got := map[string]string{}
			for _, flag := range raised {
				got[flag.Target.PointID+flag.Target.RouteID] = "none"
				if flag.RecordedCapacity != nil {
					got[flag.Target.PointID+flag.Target.RouteID] = fmt.Sprint(*flag.RecordedCapacity)
				}
			}

			if !maps.Equal(got, tc.want) {
				t.Errorf("recorded capacities = %v, want %v", got, tc.want)
			}
		})
	}
}
