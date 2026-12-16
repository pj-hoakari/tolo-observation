package repository

import (
	"context"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
)

type DangerFlagRepository interface {
	ListByEvent(ctx context.Context, eventID string) ([]domain.DangerFlag, error)
	Raise(ctx context.Context, tenantPublicID, eventID string, flag domain.DangerFlag) error
	Lower(ctx context.Context, tenantPublicID, eventID string, target domain.GraphAnchor, loweredBy string, loweredAt time.Time) (bool, error)
	MarkTogglesSent(ctx context.Context, tenantPublicID, eventID string, toggles []domain.DangerFlagToggle, sentAt time.Time) error
	DiscardRouteRecordings(ctx context.Context, tenantPublicID, eventID, routeID string, raisedUntil time.Time) error
}
