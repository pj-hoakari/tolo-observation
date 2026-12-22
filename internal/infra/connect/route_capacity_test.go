package connect

import (
	connectrpc "connectrpc.com/connect/v2"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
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

func TestObservationCycleSendsTheResolvedCapacityOfEveryRoute(t *testing.T) {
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

		if _, err := flags.Lower(ctx, testTenantPublicID, routeCapacityEventPublicID, target, "staff", raisedAt.Add(time.Second)); err != nil {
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
		"r-fixed":   "40",
		"r-one-way": "40",
	}
	if got := hints(first); !maps.Equal(got, want) {
		t.Errorf("capacity hints = %v, want %v, none for unknown routes", got, want)
	}

	for _, edge := range first.GetGraph().GetEdges() {
		want, checked := map[string]bool{"r-entered": true, "r-fixed": false}[edge.GetEdgeId()]
		if checked && (edge.DirectionChangeable == nil || edge.GetDirectionChangeable() != want) {
			t.Errorf("edge %s direction_changeable = %v, want %v", edge.GetEdgeId(), edge.DirectionChangeable, want)
		}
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

func TestEventOverviewShowsRouteControlsAndTheProposalsOfTheLastOptimizedCycle(t *testing.T) {
	const eventID = "ca9ac17e00000003"

	flow := newObservationFlow(t)
	ctx := t.Context()
	flags := dbinfra.NewPostgresDangerFlagRepository(testDB)
	directions := dbinfra.NewPostgresRouteDirectionRepository(testDB)

	addCapacityRoutes(flow.graph)

	if err := directions.Save(ctx, testTenantPublicID, eventID, "r-danger", domain.RouteDirectionToFrom); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	if err := flags.Raise(ctx, testTenantPublicID, eventID, domain.DangerFlag{
		Target: domain.GraphAnchor{RouteID: "r-danger"}, RecordedCapacity: proto.Float64(8), RaisedBy: "staff", RaisedAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("Raise() error = %v", err)
	}

	flow.flow.judgeAs(flowv1.Verdict_VERDICT_OPTIMIZED, nil)
	flow.flow.respondWith(&flowv1.OptimizationResult{
		DirectionProposal: []*flowv1.DirectionProposal{
			{EdgeId: "r-entered", ProposedDirection: flowv1.ProposedDirection_PROPOSED_DIRECTION_B_TO_A, Confidence: 0.9, ChangeType: flowv1.DirectionChangeType_DIRECTION_CHANGE_TYPE_CONVERT_ONEWAY},
			{EdgeId: "r-danger", ProposedDirection: flowv1.ProposedDirection_PROPOSED_DIRECTION_BIDIRECTIONAL, Confidence: 0.8, ChangeType: flowv1.DirectionChangeType_DIRECTION_CHANGE_TYPE_RELEASE_ONEWAY},
			{EdgeId: "r1", ProposedDirection: flowv1.ProposedDirection_PROPOSED_DIRECTION_BIDIRECTIONAL, Confidence: 1, ChangeType: flowv1.DirectionChangeType_DIRECTION_CHANGE_TYPE_KEEP},
		},
		RestrictionProposal: []*flowv1.RestrictionProposal{{
			EdgeId: "r2", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_LIMIT, LimitValue: proto.Float64(12), LimitRatio: proto.Float64(0.5),
			Reason: flowv1.RestrictionReason_RESTRICTION_REASON_RESIDUAL_TAU, Confidence: 0.7,
		}},
		DetourPaths: []*flowv1.DetourPathProposal{{OriginEdgeId: "r1", EdgeIds: []string{"r2", "r-entered"}, Confidence: 0.6}},
	}, nil)

	report := observeRoute(t, flow, eventID, "r1")
	report(t)

	flow.flow.judgeAs(flowv1.Verdict_VERDICT_SKIPPED_NO_TRIGGER, nil)
	report(t)

	res, err := flow.statusQueries.GetEventOverview(authorized(ctx, flow.token(t, eventID, "events.read"),
		&observationv1.GetEventOverviewRequest{EventId: eventID}))
	if err != nil {
		t.Fatalf("GetEventOverview() error = %v", err)
	}

	overview := res.GetOverview()

	if proposals := overview.GetLatestFlowCycle().GetProposals(); proposals != nil {
		t.Errorf("latest skipped cycle proposals = %v, want unset", proposals)
	}

	wantProposals := &observationv1.FlowProposals{
		DirectionProposals: []*observationv1.FlowDirectionProposal{
			{RouteId: "r-entered", ProposedDirection: observationv1.RouteDirection_ROUTE_DIRECTION_TO_FROM, Change: observationv1.FlowDirectionChange_FLOW_DIRECTION_CHANGE_CONVERT_ONE_WAY, Confidence: 0.9},
			{RouteId: "r-danger", ProposedDirection: observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS, Change: observationv1.FlowDirectionChange_FLOW_DIRECTION_CHANGE_RELEASE_ONE_WAY, Confidence: 0.8},
		},
		RestrictionProposals: []*observationv1.FlowRestrictionProposal{{
			RouteId: "r2", Action: observationv1.FlowRestrictionAction_FLOW_RESTRICTION_ACTION_LIMIT, LimitValue: proto.Float64(12), LimitRatio: proto.Float64(0.5),
			Reason: observationv1.FlowRestrictionReason_FLOW_RESTRICTION_REASON_RESIDUAL_STAGNATION, Confidence: 0.7,
		}},
		DetourProposals: []*observationv1.FlowDetourProposal{{OriginRouteId: "r1", RouteIds: []string{"r2", "r-entered"}, Confidence: 0.6}},
	}
	if got := overview.GetLastOptimizedFlowCycle().GetProposals(); !proto.Equal(got, wantProposals) {
		t.Errorf("last optimized proposals = %v, want %v without KEEP", got, wantProposals)
	}

	both := kernelv1.DirectionAttribute_DIRECTION_ATTRIBUTE_BOTH_WAYS
	capacity := func(value float64, source observationv1.RouteCapacitySource) *observationv1.RouteCapacity {
		return &observationv1.RouteCapacity{Value: value, Source: source}
	}

	wantControls := map[string]*observationv1.RouteControlState{
		"r1": {RouteId: "r1", DirectionAttribute: both, CurrentDirection: observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS},
		"r2": {RouteId: "r2", DirectionAttribute: both, CurrentDirection: observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS},
		"r-entered": {
			RouteId: "r-entered", DirectionAttribute: both, DirectionChangeable: true, CurrentDirection: observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS,
			Capacity: capacity(40, observationv1.RouteCapacitySource_ROUTE_CAPACITY_SOURCE_ENTERED),
		},
		"r-danger": {
			RouteId: "r-danger", DirectionAttribute: both, DirectionChangeable: true, CurrentDirection: observationv1.RouteDirection_ROUTE_DIRECTION_TO_FROM,
			Capacity: capacity(8, observationv1.RouteCapacitySource_ROUTE_CAPACITY_SOURCE_DANGER_FLAG),
		},
		"r-history": {RouteId: "r-history", DirectionAttribute: both, DirectionChangeable: true, CurrentDirection: observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS},
		"r-unknown": {RouteId: "r-unknown", DirectionAttribute: both, DirectionChangeable: true, CurrentDirection: observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS},
		"r-fixed": {
			RouteId: "r-fixed", DirectionAttribute: both, CurrentDirection: observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS,
			Capacity: capacity(40, observationv1.RouteCapacitySource_ROUTE_CAPACITY_SOURCE_ENTERED),
		},
		"r-one-way": {
			RouteId: "r-one-way", DirectionAttribute: kernelv1.DirectionAttribute_DIRECTION_ATTRIBUTE_ONE_WAY, DirectionChangeable: true,
			CurrentDirection: observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO,
			Capacity:         capacity(40, observationv1.RouteCapacitySource_ROUTE_CAPACITY_SOURCE_ENTERED),
		},
	}

	if len(overview.GetRouteControls()) != len(wantControls) {
		t.Errorf("route controls = %v, want every route of the current graph", overview.GetRouteControls())
	}

	for _, control := range overview.GetRouteControls() {
		if want := wantControls[control.GetRouteId()]; !proto.Equal(control, want) {
			t.Errorf("route control = %v, want %v", control, want)
		}
	}
}

func TestEventOverviewWithoutAPublishedGraphHasNoRouteControls(t *testing.T) {
	const eventID = "ca9ac17e00000004"

	flow := newObservationFlow(t)
	ctx := t.Context()

	flow.graph.unpublish()

	res, err := flow.statusQueries.GetEventOverview(authorized(ctx, flow.token(t, eventID, "events.read"),
		&observationv1.GetEventOverviewRequest{EventId: eventID}))
	if err != nil || len(res.GetOverview().GetRouteControls()) != 0 {
		t.Errorf("GetEventOverview() = %v, %v, want an overview without route controls", res, err)
	}

	_, err = flow.interventions.ToggleDangerFlag(authorized(ctx, flow.token(t, eventID, "events.operate"),
		&observationv1.ToggleDangerFlagRequest{EventId: eventID, Flag: &kernelv1.DangerFlag{
			Target: &kernelv1.DangerFlag_RouteId{RouteId: "r1"}, Active: true,
		}}))
	if code := connectrpc.CodeOf(err); code != connectrpc.CodeNotFound {
		t.Errorf("ToggleDangerFlag() code = %v, want %v", code, connectrpc.CodeNotFound)
	}
}

func TestEventOverviewOmitsProposalsForRoutesOutsideTheCurrentGraph(t *testing.T) {
	const eventID = "ca9ac17e00000005"

	flow := newObservationFlow(t)
	ctx := t.Context()

	addCapacityRoutes(flow.graph)

	flow.flow.judgeAs(flowv1.Verdict_VERDICT_OPTIMIZED, nil)
	flow.flow.respondWith(&flowv1.OptimizationResult{
		DirectionProposal: []*flowv1.DirectionProposal{
			{EdgeId: "r-entered", ProposedDirection: flowv1.ProposedDirection_PROPOSED_DIRECTION_A_TO_B, Confidence: 0.9, ChangeType: flowv1.DirectionChangeType_DIRECTION_CHANGE_TYPE_CONVERT_ONEWAY},
			{EdgeId: "r-danger", ProposedDirection: flowv1.ProposedDirection_PROPOSED_DIRECTION_A_TO_B, Confidence: 0.9, ChangeType: flowv1.DirectionChangeType_DIRECTION_CHANGE_TYPE_CONVERT_ONEWAY},
		},
		RestrictionProposal: []*flowv1.RestrictionProposal{
			{EdgeId: "r2", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_LIMIT, LimitRatio: proto.Float64(0.5), Confidence: 0.7},
			{EdgeId: "r-danger", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_LIMIT, LimitRatio: proto.Float64(0.5), Confidence: 0.7},
		},
		DetourPaths: []*flowv1.DetourPathProposal{
			{OriginEdgeId: "r1", EdgeIds: []string{"r2"}, Confidence: 0.6},
			{OriginEdgeId: "r-danger", EdgeIds: []string{"r2"}, Confidence: 0.6},
			{OriginEdgeId: "r1", EdgeIds: []string{"r2", "r-danger"}, Confidence: 0.6},
		},
	}, nil)

	observeRoute(t, flow, eventID, "r1")(t)

	proposedRoutes := func(t *testing.T) []string {
		t.Helper()

		res, err := flow.statusQueries.GetEventOverview(authorized(ctx, flow.token(t, eventID, "events.read"),
			&observationv1.GetEventOverviewRequest{EventId: eventID}))
		if err != nil {
			t.Fatalf("GetEventOverview() error = %v", err)
		}

		proposals := res.GetOverview().GetLastOptimizedFlowCycle().GetProposals()

		var routes []string
		for _, proposal := range proposals.GetDirectionProposals() {
			routes = append(routes, "direction "+proposal.GetRouteId())
		}

		for _, proposal := range proposals.GetRestrictionProposals() {
			routes = append(routes, "restriction "+proposal.GetRouteId())
		}

		for _, proposal := range proposals.GetDetourProposals() {
			routes = append(routes, fmt.Sprintf("detour %s %v", proposal.GetOriginRouteId(), proposal.GetRouteIds()))
		}

		return routes
	}

	flow.graph.removeRoute("r-danger")

	want := []string{"direction r-entered", "restriction r2", "detour r1 [r2]"}
	if got := proposedRoutes(t); !slices.Equal(got, want) {
		t.Errorf("proposals after r-danger left the graph = %v, want %v", got, want)
	}

	flow.graph.setUnavailable(true)

	want = []string{
		"direction r-entered", "direction r-danger", "restriction r2", "restriction r-danger",
		"detour r1 [r2]", "detour r-danger [r2]", "detour r1 [r2 r-danger]",
	}
	if got := proposedRoutes(t); !slices.Equal(got, want) {
		t.Errorf("proposals while the graph cannot be read = %v, want every proposal kept", got)
	}
}

func TestEventOverviewWithAnUnreadableGraphKeepsEverythingButRouteControls(t *testing.T) {
	const eventID = "ca9ac17e00000006"

	flow := newObservationFlow(t)
	ctx := t.Context()

	observeRoute(t, flow, eventID, "r1")(t)

	if _, err := flow.interventions.ToggleDangerFlag(authorized(ctx, flow.token(t, eventID, "events.operate"),
		&observationv1.ToggleDangerFlagRequest{EventId: eventID, Flag: &kernelv1.DangerFlag{
			Target: &kernelv1.DangerFlag_RouteId{RouteId: "r1"}, Active: true,
		}})); err != nil {
		t.Fatalf("ToggleDangerFlag() error = %v", err)
	}

	flow.graph.setUnavailable(true)

	res, err := flow.statusQueries.GetEventOverview(authorized(ctx, flow.token(t, eventID, "events.read"),
		&observationv1.GetEventOverviewRequest{EventId: eventID}))
	if err != nil {
		t.Fatalf("GetEventOverview() error = %v, want the overview without route controls", err)
	}

	overview := res.GetOverview()

	if controls := overview.GetRouteControls(); len(controls) != 0 {
		t.Errorf("route controls = %v, want none while the graph cannot be read", controls)
	}

	if overview.GetSnapshot() == nil || overview.GetLatestFlowCycle() == nil || len(overview.GetDangerFlags()) != 1 {
		t.Errorf("overview = %v, want the snapshot, the latest cycle and the raised danger flag", overview)
	}
}

func TestObservationCycleKeepsAFrozenZeroFlowP90WithoutAHistoryCapacity(t *testing.T) {
	const eventID = "ca9ac17e00000007"

	flow := newObservationFlow(t)
	ctx := t.Context()
	snapshots := dbinfra.NewPostgresSnapshotRepository(testDB)
	now := time.Now().UTC().Truncate(time.Microsecond)

	addCapacityRoutes(flow.graph)

	seed := func(windowEnd time.Time, flow float64) {
		t.Helper()

		stagnation := 1.0
		if err := snapshots.SaveSnapshot(ctx, testTenantPublicID, domain.Snapshot{
			ID:          fmt.Sprintf("seed-zero-%d", windowEnd.UnixMicro()),
			EventID:     eventID,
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
		seed(now.Add(-time.Duration(minutes)*time.Minute), 0)
	}

	report := observeRoute(t, flow, eventID, "r1")

	hint := func(req *flowv1.OptimizeRequest) *float64 {
		for _, edge := range req.GetGraph().GetEdges() {
			if edge.GetEdgeId() == "r-history" {
				return edge.CapacityHint
			}
		}

		return nil
	}

	if got := hint(report(t)); got != nil {
		t.Errorf("r-history capacity hint over a zero flow history = %v, want none", *got)
	}

	for minutes := 50; minutes >= 5; minutes -= 5 {
		seed(now.Add(-time.Duration(minutes)*time.Minute), 60)
	}

	if got := hint(report(t)); got != nil {
		t.Errorf("r-history capacity hint after busier windows = %v, want none because the frozen flow_p90 is 0", *got)
	}
}

func TestObservationCycleEstimatesTheCapacityOfANonChangeableRouteFromItsQueuedThroughput(t *testing.T) {
	const eventID = "ca9ac17e00000004"

	flow := newObservationFlow(t)
	baselines := dbinfra.NewPostgresRouteFlowBaselineRepository(testDB)

	flow.flow.watchStagnation(&flowv1.ArcWatchState{
		EdgeId:               "r1",
		PercentileBreached:   true,
		StagnationWatchSince: timestamppb.New(flow.observedStart.Add(-10 * time.Minute)),
	})

	report := observeRoute(t, flow, eventID, "r1")

	sentFlow := func(req *flowv1.OptimizeRequest) float64 {
		total := 0.0

		for _, arc := range req.GetObservations().GetArcFlows() {
			if arc.GetEdgeId() == "r1" {
				total += arc.GetFlowRate()
			}
		}

		return total
	}

	hint := func(req *flowv1.OptimizeRequest) *float64 {
		for _, edge := range req.GetGraph().GetEdges() {
			if edge.GetEdgeId() == "r1" {
				return edge.CapacityHint
			}
		}

		return nil
	}

	var flows []float64

	for cycle := range 3 {
		req := report(t)
		if got := hint(req); got != nil {
			t.Fatalf("cycle %d capacity hint = %v, want none before three queued samples", cycle, *got)
		}

		flows = append(flows, sentFlow(req))
	}

	got, err := baselines.ListQueuedThroughputs(t.Context(), eventID)
	if err != nil || !slices.Equal(got["r1"], flows) {
		t.Fatalf("queued throughputs = %v, %v, want r1 = %v", got, err, flows)
	}

	sorted := slices.Sorted(slices.Values(flows))
	if fourth := hint(report(t)); fourth == nil || *fourth != sorted[1] {
		t.Errorf("capacity hint after three samples = %v, want the median %v", fourth, sorted[1])
	}
}
