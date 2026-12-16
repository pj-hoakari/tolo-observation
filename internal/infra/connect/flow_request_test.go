package connect

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
	"github.com/pj-hoakari/tolo-observation/internal/application"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
)

func recordedOptimizeInput() application.OptimizeInput {
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	stagnation := 2.5
	people := 7.0
	recorded := 9.0
	window := func(end time.Time, forward, backward float64) domain.Snapshot {
		return domain.Snapshot{
			ID: "snapshot-" + end.Format("1504"), EventID: "event", WindowStart: end.Add(-time.Minute), WindowEnd: end,
			RouteScores: []domain.RouteScore{
				{RouteID: "r1", Forward: forward, Backward: backward, StagnationScore: &stagnation, Exhaustive: true},
				{RouteID: "r2", Forward: backward, Backward: forward, Exhaustive: true},
				{RouteID: "r-scalar", ScalarFlow: &forward},
			},
		}
	}

	snapshot := window(at, 6, 2)
	snapshot.PointScores = []domain.PointScore{{PointID: "p1", PeopleScore: &people, OccupancyDelta: new(1.0), Exhaustive: true}}

	return application.OptimizeInput{
		TenantPublicID: "tenant",
		EventType:      domain.EventTypeShortTerm,
		Graph: domain.Graph{
			EventID: "event", RevisionID: "revision",
			Points: []domain.Point{
				{ID: "p1", Type: domain.PointTypeGoal, Boundary: &domain.Boundary{Direction: domain.BoundaryDirectionEntry, Active: true}},
				{ID: "p2", Type: domain.PointTypeGoalTransitMixed},
				{ID: "p3", Type: domain.PointTypeTransitOnly},
			},
			Routes: []domain.Route{
				{ID: "r1", FromPointID: "p1", ToPointID: "p2", DirectionChangeable: true},
				{ID: "r2", FromPointID: "p2", ToPointID: "p3"},
				{ID: "r-scalar", FromPointID: "p1", ToPointID: "p3", OneWay: true},
			},
		},
		RouteDirections: map[string]domain.RouteDirection{"r1": domain.RouteDirectionToFrom},
		DangerFlags: map[domain.GraphAnchor]domain.DangerFlag{
			{RouteID: "r2"}: {ID: 1, Target: domain.GraphAnchor{RouteID: "r2"}, RecordedCapacity: &recorded, RaisedAt: at.Add(-time.Minute)},
		},
		DangerToggles:   []domain.DangerFlagToggle{{FlagID: 1, Target: domain.GraphAnchor{RouteID: "r2"}, Raised: true, OperatedAt: at.Add(-time.Minute)}},
		RouteCapacities: map[string]domain.RouteCapacity{"r1": {Value: new(40.0), Source: domain.RouteCapacitySourceEntered}},
		Snapshot:        snapshot,
		Gaps:            domain.Gaps{InvalidPointIDs: []string{"p3"}},
		SensorSetChanges: []domain.SensorSet{
			{Anchor: domain.GraphAnchor{PointID: "p2"}, ChangedAt: at.Add(-2 * time.Minute)},
		},
		History: []domain.Snapshot{window(at.Add(-2*time.Minute), 4, 1), window(at.Add(-time.Minute), 5, 3)},
		ArcHistory: []domain.ArcHistory{{
			RouteID: "r1", SampleCount: 30, P90Stagnation: 3, MeanStagnation: 1,
			FirstStart: at.Add(-3 * time.Hour), LastEnd: at,
			FlowDwell: domain.FlowDwellSummary{FlowP90: 12, FreeFlowDwellMin: new(1.5), Span: 3 * time.Hour},
		}},
		AvailableHistory: 3 * time.Hour,
		Previous: &domain.OptimizationOutcome{
			DetectionState:     []byte(`{"cooldownUntil":"2026-12-16T09:00:00Z"}`),
			OptimizationResult: []byte(`{"restrictionProposal":[{"edgeId":"r2","action":"RESTRICTION_ACTION_CLOSE","confidence":0.5}]}`),
		},
		ServerTime: at,
	}
}

func TestNewOptimizeRequestWithRestrictionProposalsOffMatchesTheRecordedRequest(t *testing.T) {
	request, err := newOptimizeRequest(recordedOptimizeInput(), DefaultFlowControlConfig())
	if err != nil {
		t.Fatalf("newOptimizeRequest() error = %v", err)
	}

	request.RequestId = nil

	got, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}

	want, err := os.ReadFile(filepath.Join("testdata", "optimize_request_restriction_off.binpb"))
	if err != nil {
		t.Fatalf("read recorded request: %v", err)
	}

	if !bytes.Equal(got, want) {
		recorded := new(flowv1.OptimizeRequest)
		if err := proto.Unmarshal(want, recorded); err != nil {
			t.Fatalf("decode recorded request: %v", err)
		}

		t.Errorf("request = %v, want the recorded %v", request, recorded)
	}
}

func TestNewOptimizeRequestWithRestrictionProposalsOnSendsTheThresholdAndTheDirectionalFlows(t *testing.T) {
	input := recordedOptimizeInput()

	off, err := newOptimizeRequest(input, DefaultFlowControlConfig())
	if err != nil {
		t.Fatalf("newOptimizeRequest(off) error = %v", err)
	}

	input.RestrictionProposalsEnabled = true

	on, err := newOptimizeRequest(input, DefaultFlowControlConfig())
	if err != nil {
		t.Fatalf("newOptimizeRequest(on) error = %v", err)
	}

	if !on.GetConfig().GetRestrictionProposalEnabled() || on.GetConfig().TauDangerThreshold == nil || on.GetConfig().GetTauDangerThreshold() != 1.5 {
		t.Errorf("config restriction_proposal_enabled/tau_danger_threshold = %v/%v, want true/1.5",
			on.GetConfig().GetRestrictionProposalEnabled(), on.GetConfig().TauDangerThreshold)
	}

	if on.GetConfig().GetPunctureTriggerEnabled() {
		t.Error("config puncture_trigger_enabled = true, want it left off")
	}

	got := map[string]string{}

	for _, series := range on.GetHistoryDigest().GetWindowSeries() {
		for _, directional := range series.GetDirectionalFlowSamples().GetSeries() {
			var values []float64
			for _, sample := range directional.GetSamples() {
				values = append(values, sample.GetValue())
			}

			got[series.GetEdgeId()+"/"+directional.GetDirection().String()] = fmt.Sprint(values)
		}
	}

	want := map[string]string{
		"r1/FLOW_DIRECTION_A_TO_B": "[4 5]",
		"r1/FLOW_DIRECTION_B_TO_A": "[1 3]",
		"r2/FLOW_DIRECTION_A_TO_B": "[1 3]",
		"r2/FLOW_DIRECTION_B_TO_A": "[4 5]",
	}
	if !maps.Equal(got, want) {
		t.Errorf("directional flow samples = %v, want %v", got, want)
	}

	on.RequestId, off.RequestId = nil, nil
	on.Config.RestrictionProposalEnabled = proto.Bool(false)
	on.Config.TauDangerThreshold = nil

	for _, series := range on.GetHistoryDigest().GetWindowSeries() {
		series.DirectionalFlowSamples = nil
	}

	if !proto.Equal(on, off) {
		t.Errorf("request with restriction proposals on differs beyond the threshold and the directional flows:\n%v\nwant\n%v", on, off)
	}
}

func TestObservationCycleRequestsRestrictionProposalsOnlyWhileTheEventEnablesThem(t *testing.T) {
	const eventID = "5e57e1c7105e0001"

	flow := newObservationFlow(t)
	report := observeRoute(t, flow, eventID, "r1")

	setEnabled := func(t *testing.T, enabled bool) {
		t.Helper()

		if _, err := flow.settings.UpdateObservationSettings(authorized(t.Context(), flow.token(t, eventID, "events.manage"),
			&observationv1.UpdateObservationSettingsRequest{EventId: eventID, Settings: &observationv1.ObservationSettings{
				HistoryWindowDays: 30, EventType: observationv1.EventType_EVENT_TYPE_SHORT_TERM, RestrictionProposalsEnabled: enabled,
			}})); err != nil {
			t.Fatalf("UpdateObservationSettings() error = %v", err)
		}
	}

	if config := report(t).GetConfig(); config.GetRestrictionProposalEnabled() || config.TauDangerThreshold != nil {
		t.Errorf("config before the switch is turned on = %v/%v, want false/unset", config.GetRestrictionProposalEnabled(), config.TauDangerThreshold)
	}

	setEnabled(t, true)

	req := report(t)
	if config := req.GetConfig(); !config.GetRestrictionProposalEnabled() || config.GetTauDangerThreshold() != 1.5 {
		t.Errorf("config with the switch on = %v/%v, want true/1.5", config.GetRestrictionProposalEnabled(), config.TauDangerThreshold)
	}

	if !slices.ContainsFunc(req.GetHistoryDigest().GetWindowSeries(), func(series *flowv1.ArcWindowSeries) bool {
		return series.GetEdgeId() == "r1" && len(series.GetDirectionalFlowSamples().GetSeries()) == 2
	}) {
		t.Errorf("window series = %v, want directional flow samples for r1", req.GetHistoryDigest().GetWindowSeries())
	}

	setEnabled(t, false)

	req = report(t)
	if req.GetConfig().GetRestrictionProposalEnabled() || slices.ContainsFunc(req.GetHistoryDigest().GetWindowSeries(),
		func(series *flowv1.ArcWindowSeries) bool { return series.DirectionalFlowSamples != nil }) {
		t.Errorf("request after the switch is turned off = %v, want no restriction proposals and no directional flows", req)
	}
}

func TestNewOptimizeRequestWithRestrictionProposalsOffStillSendsAClosedRouteDisabled(t *testing.T) {
	input := recordedOptimizeInput()
	input.ClosedRoutes = map[string]bool{"r2": true}
	input.RouteRestrictionChanges = []domain.RouteRestriction{{RouteID: "r2", Closed: true, OperatedAt: input.ServerTime.Add(-time.Minute)}}

	request, err := newOptimizeRequest(input, DefaultFlowControlConfig())
	if err != nil {
		t.Fatalf("newOptimizeRequest() error = %v", err)
	}

	if request.GetConfig().GetRestrictionProposalEnabled() || request.GetConfig().TauDangerThreshold != nil {
		t.Errorf("config = %v/%v, want restriction proposals off", request.GetConfig().GetRestrictionProposalEnabled(), request.GetConfig().TauDangerThreshold)
	}

	enabled := map[string]bool{}
	for _, edge := range request.GetGraph().GetEdges() {
		enabled[edge.GetEdgeId()] = edge.GetEnabled()
	}

	if want := map[string]bool{"r1": true, "r2": false, "r-scalar": true}; !maps.Equal(enabled, want) {
		t.Errorf("edge enabled = %v, want %v", enabled, want)
	}

	if !slices.ContainsFunc(request.GetEvents(), func(event *flowv1.Event) bool {
		return event.GetKind() == flowv1.EventKind_EVENT_KIND_DISABLE && event.GetTargetId() == "edge:r2"
	}) {
		t.Errorf("events = %v, want DISABLE for r2", request.GetEvents())
	}
}
