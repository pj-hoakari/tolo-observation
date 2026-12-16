package connect

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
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
