package connect

import (
	"context"
	"maps"
	"testing"

	connectrpc "connectrpc.com/connect/v2"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
	dbinfra "github.com/pj-hoakari/tolo-observation/internal/infra/db"
)

const routeDirectionEventPublicID = "d1ec7e0d1ec7e0d1"

func TestSetRouteDirection(t *testing.T) {
	flow := newObservationFlow(t)
	ctx := context.Background()
	token := flow.token(t, routeDirectionEventPublicID, "events.operate")
	stored := dbinfra.NewPostgresRouteDirectionRepository(testDB)

	flow.graph.addRoute(&kernelv1.Route{
		RouteId: "r-one-way", FromPointId: "p3", ToPointId: "p4", Direction: kernelv1.DirectionAttribute_DIRECTION_ATTRIBUTE_ONE_WAY,
	})

	set := func(token, eventID, routeID string, direction observationv1.RouteDirection) error {
		_, err := flow.interventions.SetRouteDirection(authorized(ctx, token, &observationv1.SetRouteDirectionRequest{
			EventId: eventID, RouteId: routeID, Direction: direction,
		}))

		return err
	}

	directions := func(t *testing.T) map[string]domain.RouteDirection {
		t.Helper()

		got, err := stored.ListByEvent(ctx, routeDirectionEventPublicID)
		if err != nil {
			t.Fatalf("ListByEvent() error = %v", err)
		}

		return got
	}

	t.Run("stores a one-way direction and deletes it on both ways", func(t *testing.T) {
		steps := []struct {
			routeID   string
			direction observationv1.RouteDirection
			want      map[string]domain.RouteDirection
		}{
			{"r1", observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO, map[string]domain.RouteDirection{"r1": domain.RouteDirectionFromTo}},
			{"r2", observationv1.RouteDirection_ROUTE_DIRECTION_TO_FROM, map[string]domain.RouteDirection{
				"r1": domain.RouteDirectionFromTo, "r2": domain.RouteDirectionToFrom,
			}},
			{"r1", observationv1.RouteDirection_ROUTE_DIRECTION_TO_FROM, map[string]domain.RouteDirection{
				"r1": domain.RouteDirectionToFrom, "r2": domain.RouteDirectionToFrom,
			}},
			{"r1", observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS, map[string]domain.RouteDirection{"r2": domain.RouteDirectionToFrom}},
			{"r2", observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS, map[string]domain.RouteDirection{}},
			{"r2", observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS, map[string]domain.RouteDirection{}},
		}

		for _, step := range steps {
			if err := set(token, routeDirectionEventPublicID, step.routeID, step.direction); err != nil {
				t.Fatalf("SetRouteDirection(%s, %v) error = %v", step.routeID, step.direction, err)
			}

			if got := directions(t); !maps.Equal(got, step.want) {
				t.Errorf("after %s %v: directions = %v, want %v", step.routeID, step.direction, got, step.want)
			}
		}
	})

	t.Run("rejects requests it cannot apply", func(t *testing.T) {
		cases := []struct {
			name      string
			token     string
			eventID   string
			routeID   string
			direction observationv1.RouteDirection
			want      connectrpc.Code
		}{
			{"empty event", token, "", "r1", observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO, connectrpc.CodeInvalidArgument},
			{"empty route", token, routeDirectionEventPublicID, "", observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO, connectrpc.CodeInvalidArgument},
			{"unspecified direction", token, routeDirectionEventPublicID, "r1", observationv1.RouteDirection_ROUTE_DIRECTION_UNSPECIFIED, connectrpc.CodeInvalidArgument},
			{"unknown direction", token, routeDirectionEventPublicID, "r1", observationv1.RouteDirection(9), connectrpc.CodeInvalidArgument},
			{"route outside the graph", token, routeDirectionEventPublicID, "r-missing", observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO, connectrpc.CodeNotFound},
			{"authored one-way route", token, routeDirectionEventPublicID, "r-one-way", observationv1.RouteDirection_ROUTE_DIRECTION_TO_FROM, connectrpc.CodeFailedPrecondition},
			{"authored one-way route in its own direction", token, routeDirectionEventPublicID, "r-one-way", observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO, connectrpc.CodeFailedPrecondition},
			{"token for another event", flow.token(t, otherEventPublicID, "events.operate"), routeDirectionEventPublicID, "r1", observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO, connectrpc.CodePermissionDenied},
			{"token without events.operate", flow.token(t, routeDirectionEventPublicID, "events.read"), routeDirectionEventPublicID, "r1", observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO, connectrpc.CodePermissionDenied},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := connectrpc.CodeOf(set(tc.token, tc.eventID, tc.routeID, tc.direction)); got != tc.want {
					t.Errorf("code = %v, want %v", got, tc.want)
				}
			})
		}

		if got := directions(t); len(got) != 0 {
			t.Errorf("directions after rejected requests = %v, want none", got)
		}
	})

	t.Run("accepts both ways on an authored one-way route without storing anything", func(t *testing.T) {
		if err := set(token, routeDirectionEventPublicID, "r-one-way", observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS); err != nil {
			t.Fatalf("SetRouteDirection() error = %v", err)
		}

		if got := directions(t); len(got) != 0 {
			t.Errorf("directions = %v, want none", got)
		}
	})
}

func TestObservationCycleSendsTheStoredDirectionsOfTwoWayRoutes(t *testing.T) {
	const eventID = "d1ec7e0d1ec7e0d2"

	flow := newObservationFlow(t)
	stored := dbinfra.NewPostgresRouteDirectionRepository(testDB)

	flow.graph.addRoute(&kernelv1.Route{
		RouteId: "r-one-way", FromPointId: "p3", ToPointId: "p4", Direction: kernelv1.DirectionAttribute_DIRECTION_ATTRIBUTE_ONE_WAY,
	})

	for routeID, direction := range map[string]domain.RouteDirection{
		"r1":        domain.RouteDirectionFromTo,
		"r2":        domain.RouteDirectionToFrom,
		"r-one-way": domain.RouteDirectionToFrom,
		"r-removed": domain.RouteDirectionToFrom,
	} {
		if err := stored.Save(t.Context(), testTenantPublicID, eventID, routeID, direction); err != nil {
			t.Fatalf("Save(%s) error = %v", routeID, err)
		}
	}

	reportForOperation(t, flow, eventID)

	requests, _ := flow.flow.received()
	if len(requests) == 0 {
		t.Fatal("Optimize received no request")
	}

	got := map[string]string{}
	for _, edge := range requests[len(requests)-1].GetGraph().GetEdges() {
		got[edge.GetEdgeId()] = edge.GetDirectionConstraint().String() + "/" + edge.GetCurrentDirection().String()
	}

	want := map[string]string{
		"r1":        "DIRECTION_CONSTRAINT_BIDIRECTIONAL_PRIOR/CURRENT_DIRECTION_A_TO_B",
		"r2":        "DIRECTION_CONSTRAINT_BIDIRECTIONAL_PRIOR/CURRENT_DIRECTION_B_TO_A",
		"r-one-way": "DIRECTION_CONSTRAINT_ONEWAY_A_TO_B_PRIOR/CURRENT_DIRECTION_A_TO_B",
	}
	if !maps.Equal(got, want) {
		t.Errorf("edge directions = %v, want %v", got, want)
	}
}
