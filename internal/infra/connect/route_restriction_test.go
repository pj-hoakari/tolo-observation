package connect

import (
	"testing"
	"time"

	connectrpc "connectrpc.com/connect/v2"

	"github.com/pj-hoakari/internal-jwt-handling/jwtgen"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
	dbinfra "github.com/pj-hoakari/tolo-observation/internal/infra/db"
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
