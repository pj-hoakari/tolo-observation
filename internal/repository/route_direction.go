package repository

import (
	"context"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
)

type RouteDirectionRepository interface {
	ListByEvent(ctx context.Context, eventID string) (map[string]domain.RouteDirection, error)
	Save(ctx context.Context, tenantPublicID, eventID, routeID string, direction domain.RouteDirection) error
}
