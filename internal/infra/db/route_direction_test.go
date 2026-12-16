package db

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

func TestRouteDirectionSaveReplacesAndDeletes(t *testing.T) {
	ctx := withTenant(context.Background(), "tenant-route-direction")
	repo := NewPostgresRouteDirectionRepository(testDB)

	const eventID = "event-route-direction"

	steps := []struct {
		routeID   string
		direction domain.RouteDirection
		want      map[string]domain.RouteDirection
	}{
		{"r1", domain.RouteDirectionFromTo, map[string]domain.RouteDirection{"r1": domain.RouteDirectionFromTo}},
		{"r2", domain.RouteDirectionToFrom, map[string]domain.RouteDirection{"r1": domain.RouteDirectionFromTo, "r2": domain.RouteDirectionToFrom}},
		{"r1", domain.RouteDirectionToFrom, map[string]domain.RouteDirection{"r1": domain.RouteDirectionToFrom, "r2": domain.RouteDirectionToFrom}},
		{"r2", domain.RouteDirectionBothWays, map[string]domain.RouteDirection{"r1": domain.RouteDirectionToFrom}},
		{"r3", domain.RouteDirectionBothWays, map[string]domain.RouteDirection{"r1": domain.RouteDirectionToFrom}},
	}

	for _, step := range steps {
		if err := repo.Save(ctx, "tenant-route-direction", eventID, step.routeID, step.direction); err != nil {
			t.Fatalf("Save(%s, %v) error = %v", step.routeID, step.direction, err)
		}

		got, err := repo.ListByEvent(ctx, eventID)
		if err != nil {
			t.Fatalf("ListByEvent() error = %v", err)
		}

		if !maps.Equal(got, step.want) {
			t.Errorf("after %s %v: directions = %v, want %v", step.routeID, step.direction, got, step.want)
		}
	}

	if got, err := repo.ListByEvent(ctx, "event-route-direction-none"); err != nil || len(got) != 0 {
		t.Errorf("ListByEvent(no rows) = %v, %v, want empty", got, err)
	}
}

func TestRouteDirectionStaysWithItsTenant(t *testing.T) {
	ctx := context.Background()
	repo := NewPostgresRouteDirectionRepository(testDB)

	const eventID = "event-route-direction-tenant"

	if err := repo.Save(ctx, "tenant-route-owner", eventID, "r1", domain.RouteDirectionFromTo); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	if err := repo.Save(ctx, "tenant-route-other", eventID, "r1", domain.RouteDirectionToFrom); !errors.Is(err, tenantctx.ErrMismatch) {
		t.Errorf("Save(other tenant) error = %v, want %v", err, tenantctx.ErrMismatch)
	}

	if err := repo.Save(ctx, "tenant-route-other", eventID, "r1", domain.RouteDirectionBothWays); err != nil {
		t.Fatalf("Save(other tenant, both ways) error = %v", err)
	}

	if _, err := repo.ListByEvent(withTenant(ctx, "tenant-route-other"), eventID); !errors.Is(err, tenantctx.ErrMismatch) {
		t.Errorf("ListByEvent(other tenant) error = %v, want %v", err, tenantctx.ErrMismatch)
	}

	got, err := repo.ListByEvent(withTenant(ctx, "tenant-route-owner"), eventID)
	if want := map[string]domain.RouteDirection{"r1": domain.RouteDirectionFromTo}; err != nil || !maps.Equal(got, want) {
		t.Errorf("ListByEvent(owner) = %v, %v, want %v", got, err, want)
	}
}
