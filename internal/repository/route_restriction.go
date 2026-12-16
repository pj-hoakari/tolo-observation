package repository

import (
	"context"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
)

type RouteRestrictionRepository interface {
	ListByEvent(ctx context.Context, eventID string) ([]domain.RouteRestriction, error)
	Close(ctx context.Context, tenantPublicID, eventID, routeID, operatedBy string, operatedAt time.Time) error
	Reopen(ctx context.Context, tenantPublicID, eventID, routeID, operatedBy string, operatedAt time.Time) error
	MarkDelivered(ctx context.Context, tenantPublicID, eventID string, delivered []domain.RouteRestriction) error
}
