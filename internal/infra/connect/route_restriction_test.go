package connect

import (
	"slices"
	"testing"
	"time"

	connectrpc "connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/pj-hoakari/internal-jwt-handling/jwtgen"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
	dbinfra "github.com/pj-hoakari/tolo-observation/internal/infra/db"
	operationv1 "github.com/pj-hoakari/tolo-operation/gen/tolo/operation/v1"
)

func setRouteRestriction(t *testing.T, flow observationFlow, token, eventID, routeID string, closed bool) error {
	t.Helper()

	_, err := flow.interventions.SetRouteRestriction(authorized(t.Context(), token, &observationv1.SetRouteRestrictionRequest{
		EventId: eventID, RouteId: routeID, Closed: closed,
	}))

	return err
}

func storedRouteRestrictions(t *testing.T, eventID string) map[string]domain.RouteRestriction {
	t.Helper()

	restrictions, err := dbinfra.NewPostgresRouteRestrictionRepository(testDB).ListByEvent(t.Context(), eventID)
	if err != nil {
		t.Fatalf("ListByEvent() error = %v", err)
	}

	byRoute := map[string]domain.RouteRestriction{}
	for _, restriction := range restrictions {
		byRoute[restriction.RouteID] = restriction
	}

	return byRoute
}

func TestSetRouteRestriction(t *testing.T) {
	const eventID = "c105ed0000000001"

	flow := newObservationFlow(t)
	token := flow.token(t, eventID, "events.operate")

	set := func(t *testing.T, routeID string, closed bool) {
		t.Helper()

		if err := setRouteRestriction(t, flow, token, eventID, routeID, closed); err != nil {
			t.Fatalf("SetRouteRestriction(%s, closed=%v) error = %v", routeID, closed, err)
		}
	}

	t.Run("closes a route of the current graph and keeps the first closing on a repeat", func(t *testing.T) {
		before := time.Now().Truncate(time.Microsecond)

		set(t, "r1", true)

		closed := storedRouteRestrictions(t, eventID)["r1"]
		if !closed.Closed || closed.OperatedBy != jwtgen.DefaultSubject || closed.OperatedAt.Before(before) || closed.DeliveredClosed {
			t.Fatalf("r1 = %+v, want closed by %s at or after %v and not yet delivered", closed, jwtgen.DefaultSubject, before)
		}

		set(t, "r1", true)

		if again := storedRouteRestrictions(t, eventID)["r1"]; again != closed {
			t.Errorf("r1 after a repeated close = %+v, want %+v unchanged", again, closed)
		}
	})

	t.Run("reopens a closed route and keeps succeeding without changing anything", func(t *testing.T) {
		set(t, "r1", false)

		reopened := storedRouteRestrictions(t, eventID)["r1"]
		if reopened.Closed {
			t.Fatalf("r1 = %+v, want reopened", reopened)
		}

		set(t, "r1", false)
		set(t, "r2", false)
		set(t, "r-missing", false)

		got := storedRouteRestrictions(t, eventID)
		if len(got) != 1 || got["r1"] != reopened {
			t.Errorf("restrictions after repeated and never closed reopenings = %+v, want only r1 unchanged at %+v", got, reopened)
		}
	})

	t.Run("reopens a closed route that left the graph", func(t *testing.T) {
		flow.graph.addRoute(&kernelv1.Route{RouteId: "r-leaving", FromPointId: "p3", ToPointId: "p4"})
		set(t, "r-leaving", true)
		flow.graph.removeRoute("r-leaving")

		set(t, "r-leaving", false)

		if got := storedRouteRestrictions(t, eventID)["r-leaving"]; got.Closed {
			t.Errorf("r-leaving = %+v, want reopened", got)
		}
	})

	t.Run("rejects requests it cannot apply", func(t *testing.T) {
		cases := []struct {
			name    string
			token   string
			eventID string
			routeID string
			closed  bool
			want    connectrpc.Code
		}{
			{"empty event", token, "", "r2", true, connectrpc.CodeInvalidArgument},
			{"empty route", token, eventID, "", true, connectrpc.CodeInvalidArgument},
			{"closing a route outside the graph", token, eventID, "r-missing", true, connectrpc.CodeNotFound},
			{"token for another event", flow.token(t, otherEventPublicID, "events.operate"), eventID, "r2", true, connectrpc.CodePermissionDenied},
			{"token without events.operate", flow.token(t, eventID, "events.read"), eventID, "r2", true, connectrpc.CodePermissionDenied},
			{"reopening with a token without events.operate", flow.token(t, eventID, "events.read"), eventID, "r2", false, connectrpc.CodePermissionDenied},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := connectrpc.CodeOf(setRouteRestriction(t, flow, tc.token, tc.eventID, tc.routeID, tc.closed)); got != tc.want {
					t.Errorf("code = %v, want %v", got, tc.want)
				}
			})
		}

		if got := storedRouteRestrictions(t, eventID); got["r2"].Closed || got["r-missing"].Closed {
			t.Errorf("restrictions after rejected requests = %+v, want r2 and r-missing open", got)
		}
	})

	t.Run("rejects closing while no graph is published but still reopens", func(t *testing.T) {
		set(t, "r2", true)
		flow.graph.unpublish()

		if got := connectrpc.CodeOf(setRouteRestriction(t, flow, token, eventID, "r1", true)); got != connectrpc.CodeNotFound {
			t.Errorf("close code = %v, want %v", got, connectrpc.CodeNotFound)
		}

		set(t, "r2", false)

		if got := storedRouteRestrictions(t, eventID); got["r1"].Closed || got["r2"].Closed {
			t.Errorf("restrictions = %+v, want r1 and r2 open", got)
		}
	})
}

func disabledEdges(req *flowv1.OptimizeRequest) []string {
	var disabled []string

	for _, edge := range req.GetGraph().GetEdges() {
		if !edge.GetEnabled() {
			disabled = append(disabled, edge.GetEdgeId())
		}
	}

	return disabled
}

func sentRestrictionEvents(req *flowv1.OptimizeRequest) []string {
	var events []string

	for _, event := range req.GetEvents() {
		if event.GetKind() == flowv1.EventKind_EVENT_KIND_DISABLE || event.GetKind() == flowv1.EventKind_EVENT_KIND_ENABLE {
			events = append(events, event.GetKind().String()+" "+event.GetTargetId())
		}
	}

	return events
}

func TestObservationCycleSendsAClosedRouteAsADisabledEdgeAndEachChangeOnce(t *testing.T) {
	const eventID = "c105ed0000000002"

	flow := newObservationFlow(t)
	token := flow.token(t, eventID, "events.operate")
	report := observeRoute(t, flow, eventID, "r1")

	set := func(t *testing.T, routeID string, closed bool) {
		t.Helper()

		if err := setRouteRestriction(t, flow, token, eventID, routeID, closed); err != nil {
			t.Fatalf("SetRouteRestriction(%s, closed=%v) error = %v", routeID, closed, err)
		}
	}

	check := func(t *testing.T, step string, req *flowv1.OptimizeRequest, wantDisabled, wantEvents []string) {
		t.Helper()

		if got := disabledEdges(req); !slices.Equal(got, wantDisabled) {
			t.Errorf("%s: disabled edges = %v, want %v", step, got, wantDisabled)
		}

		if got := sentRestrictionEvents(req); !slices.Equal(got, wantEvents) {
			t.Errorf("%s: restriction events = %v, want %v", step, got, wantEvents)
		}
	}

	check(t, "before any closing", report(t), nil, nil)

	set(t, "r2", true)
	check(t, "after closing r2", report(t), []string{"r2"}, []string{"EVENT_KIND_DISABLE edge:r2"})
	check(t, "the cycle after", report(t), []string{"r2"}, nil)

	set(t, "r2", false)
	check(t, "after reopening r2", report(t), nil, []string{"EVENT_KIND_ENABLE edge:r2"})
	check(t, "the cycle after", report(t), nil, nil)

	set(t, "r1", true)
	set(t, "r1", false)
	check(t, "after closing and reopening r1 within one cycle", report(t), nil, nil)

	set(t, "r2", true)
	flow.flow.setUnavailable(true)
	report(t)
	flow.flow.setUnavailable(false)
	check(t, "after a failed cycle", report(t), []string{"r2"}, []string{"EVENT_KIND_DISABLE edge:r2"})

	flow.graph.addRoute(&kernelv1.Route{RouteId: "r-leaving", FromPointId: "p3", ToPointId: "p4"})
	set(t, "r-leaving", true)
	flow.graph.removeRoute("r-leaving")

	req := report(t)
	check(t, "after a closed route left the graph", req, []string{"r2"}, nil)
	assertReferencesOnlyGraphElements(t, req)

	if got := storedRouteRestrictions(t, eventID)["r-leaving"]; !got.Closed {
		t.Errorf("r-leaving = %+v, want still closed while outside the graph", got)
	}
}

func TestObservationCycleKeepsARouteClosedAcrossASensorSetChange(t *testing.T) {
	const eventID = "c105ed0000000003"

	flow := newObservationFlow(t)

	if err := dbinfra.NewPostgresSnapshotRepository(testDB).SaveSensorSets(t.Context(), eventID, []domain.SensorSet{{
		Anchor: domain.GraphAnchor{RouteID: "r1"}, ObservationPointIDs: []domain.ObservationPointID{"replaced-camera"},
	}}); err != nil {
		t.Fatalf("SaveSensorSets() error = %v", err)
	}

	if err := setRouteRestriction(t, flow, flow.token(t, eventID, "events.operate"), eventID, "r1", true); err != nil {
		t.Fatalf("SetRouteRestriction() error = %v", err)
	}

	req := observeRoute(t, flow, eventID, "r1")(t)

	if !slices.ContainsFunc(req.GetEvents(), func(event *flowv1.Event) bool {
		return event.GetKind() == flowv1.EventKind_EVENT_KIND_SENSOR_SET_CHANGED && event.GetTargetId() == "edge:r1"
	}) {
		t.Fatalf("events = %v, want SENSOR_SET_CHANGED for r1", req.GetEvents())
	}

	if got := disabledEdges(req); !slices.Equal(got, []string{"r1"}) {
		t.Errorf("disabled edges = %v, want r1 kept closed", got)
	}

	if got := storedRouteRestrictions(t, eventID)["r1"]; !got.Closed || !got.DeliveredClosed {
		t.Errorf("r1 = %+v, want closed and delivered", got)
	}
}

func TestEventOverviewShowsRouteRestrictionsAndOnlyActionableRestrictionProposals(t *testing.T) {
	const eventID = "c105ed0000000004"

	flow := newObservationFlow(t)
	ctx := t.Context()
	token := flow.token(t, eventID, "events.operate")

	flow.flow.judgeAs(flowv1.Verdict_VERDICT_OPTIMIZED, nil)
	flow.flow.respondWith(&flowv1.OptimizationResult{
		RestrictionProposal: []*flowv1.RestrictionProposal{
			{EdgeId: "r1", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_CLOSE, Reason: flowv1.RestrictionReason_RESTRICTION_REASON_UNDRAINABLE_STAGNATION, Confidence: 0.9},
			{EdgeId: "r2", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_CLOSE, Confidence: 0.7},
			{EdgeId: "r2", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_LIMIT, LimitValue: proto.Float64(6), LimitRatio: proto.Float64(0.5), Reason: flowv1.RestrictionReason_RESTRICTION_REASON_RESIDUAL_TAU, Confidence: 0.8},
			{EdgeId: "r2", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_LIMIT, LimitValue: proto.Float64(12), LimitRatio: proto.Float64(1), Confidence: 0.8},
			{EdgeId: "r1", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_LIMIT, LimitValue: proto.Float64(3), Confidence: 0.5},
			{EdgeId: "r2", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_RESUME, Confidence: 0.9},
			{EdgeId: "r-gone", Action: flowv1.RestrictionAction_RESTRICTION_ACTION_CLOSE, Confidence: 0.9},
		},
	}, nil)

	observeRoute(t, flow, eventID, "r1")(t)

	for _, step := range []struct {
		routeID string
		closed  bool
	}{{"r1", true}, {"r1", false}, {"r2", true}} {
		if err := setRouteRestriction(t, flow, token, eventID, step.routeID, step.closed); err != nil {
			t.Fatalf("SetRouteRestriction(%s, closed=%v) error = %v", step.routeID, step.closed, err)
		}
	}

	res, err := flow.statusQueries.GetEventOverview(authorized(ctx, flow.token(t, eventID, "events.read"),
		&observationv1.GetEventOverviewRequest{EventId: eventID}))
	if err != nil {
		t.Fatalf("GetEventOverview() error = %v", err)
	}

	overview := res.GetOverview()

	want := []*observationv1.FlowRestrictionProposal{
		{
			RouteId: "r1", Action: observationv1.FlowRestrictionAction_FLOW_RESTRICTION_ACTION_CLOSE,
			Reason: observationv1.FlowRestrictionReason_FLOW_RESTRICTION_REASON_UNDRAINABLE_STAGNATION, Confidence: 0.9,
		},
		{
			RouteId: "r2", Action: observationv1.FlowRestrictionAction_FLOW_RESTRICTION_ACTION_LIMIT, LimitValue: proto.Float64(6), LimitRatio: proto.Float64(0.5),
			Reason: observationv1.FlowRestrictionReason_FLOW_RESTRICTION_REASON_RESIDUAL_STAGNATION, Confidence: 0.8,
		},
	}

	for name, cycle := range map[string]*observationv1.FlowCycle{"latest": overview.GetLatestFlowCycle(), "last optimized": overview.GetLastOptimizedFlowCycle()} {
		if got := cycle.GetProposals().GetRestrictionProposals(); !slices.EqualFunc(got, want, func(a, b *observationv1.FlowRestrictionProposal) bool {
			return proto.Equal(a, b)
		}) {
			t.Errorf("%s restriction proposals = %v, want only CLOSE of open routes and LIMIT below the observed flow in the graph %v", name, got, want)
		}
	}

	calls := flow.operation.received("RequestProposalDelivery")
	if len(calls) != 1 {
		t.Fatalf("RequestProposalDelivery received %d calls, want 1", len(calls))
	}

	delivery, _ := calls[0].request.(*operationv1.RequestProposalDeliveryRequest)

	var delivered []string
	for _, proposal := range delivery.GetFlowProposals().GetRestrictionProposals() {
		delivered = append(delivered, proposal.GetAction().String()+" "+proposal.GetRouteId())
	}

	wantDelivered := []string{"RESTRICTION_ACTION_CLOSE r1", "RESTRICTION_ACTION_CLOSE r2", "RESTRICTION_ACTION_LIMIT r2", "RESTRICTION_ACTION_CLOSE r-gone"}
	if !slices.Equal(delivered, wantDelivered) {
		t.Errorf("restriction proposals delivered to Operation = %v, want %v filtered as in the overview", delivered, wantDelivered)
	}

	restrictions := storedRouteRestrictions(t, eventID)
	wantRestrictions := map[string]*observationv1.RouteRestriction{
		"r1": {Closed: false, OperatedBy: jwtgen.DefaultSubject, OperatedAt: timestamppb.New(restrictions["r1"].OperatedAt)},
		"r2": {Closed: true, OperatedBy: jwtgen.DefaultSubject, OperatedAt: timestamppb.New(restrictions["r2"].OperatedAt)},
	}

	for _, control := range overview.GetRouteControls() {
		if got, want := control.GetRestriction(), wantRestrictions[control.GetRouteId()]; !proto.Equal(got, want) {
			t.Errorf("route %s restriction = %v, want %v", control.GetRouteId(), got, want)
		}
	}
}
