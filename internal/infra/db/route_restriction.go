package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

type PostgresRouteRestrictionRepository struct {
	db *sqlx.DB
}

func NewPostgresRouteRestrictionRepository(db *sqlx.DB) *PostgresRouteRestrictionRepository {
	return &PostgresRouteRestrictionRepository{db: db}
}

type routeRestrictionRow struct {
	RouteID         string    `db:"route_id"`
	TenantPublicID  string    `db:"tenant_public_id"`
	Closed          bool      `db:"closed"`
	OperatedBy      string    `db:"operated_by"`
	OperatedAt      time.Time `db:"operated_at"`
	DeliveredClosed bool      `db:"delivered_closed"`
}

func (r *PostgresRouteRestrictionRepository) ListByEvent(ctx context.Context, eventID string) ([]domain.RouteRestriction, error) {
	var rows []routeRestrictionRow

	if err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		SELECT route_id, tenant_public_id, closed, operated_by, operated_at, delivered_closed
		FROM route_restrictions
		WHERE event_id = $1
		ORDER BY operated_at, route_id`, eventID); err != nil {
		return nil, fmt.Errorf("select route restrictions: %w", err)
	}

	restrictions := make([]domain.RouteRestriction, 0, len(rows))

	for _, row := range rows {
		if err := tenantctx.VerifyOwnership(ctx, row.TenantPublicID); err != nil {
			return nil, err
		}

		restrictions = append(restrictions, domain.RouteRestriction{
			RouteID:         row.RouteID,
			Closed:          row.Closed,
			OperatedBy:      row.OperatedBy,
			OperatedAt:      row.OperatedAt,
			DeliveredClosed: row.DeliveredClosed,
		})
	}

	return restrictions, nil
}

func (r *PostgresRouteRestrictionRepository) Close(
	ctx context.Context,
	tenantPublicID, eventID, routeID, operatedBy string,
	operatedAt time.Time,
) error {
	if _, err := Executor(ctx, r.db).ExecContext(ctx, `
		INSERT INTO route_restrictions (event_id, route_id, tenant_public_id, closed, operated_by, operated_at)
		VALUES ($1, $2, $3, true, $4, $5)
		ON CONFLICT (event_id, route_id) DO UPDATE
		SET closed = true, operated_by = EXCLUDED.operated_by, operated_at = EXCLUDED.operated_at
		WHERE route_restrictions.tenant_public_id = EXCLUDED.tenant_public_id AND NOT route_restrictions.closed`,
		eventID, routeID, tenantPublicID, operatedBy, operatedAt); err != nil {
		return fmt.Errorf("close route: %w", err)
	}

	return nil
}

func (r *PostgresRouteRestrictionRepository) Reopen(
	ctx context.Context,
	tenantPublicID, eventID, routeID, operatedBy string,
	operatedAt time.Time,
) error {
	if _, err := Executor(ctx, r.db).ExecContext(ctx, `
		UPDATE route_restrictions
		SET closed = false, operated_by = $4, operated_at = $5
		WHERE event_id = $1 AND route_id = $2 AND tenant_public_id = $3 AND closed`,
		eventID, routeID, tenantPublicID, operatedBy, operatedAt); err != nil {
		return fmt.Errorf("reopen route: %w", err)
	}

	return nil
}

func (r *PostgresRouteRestrictionRepository) MarkDelivered(
	ctx context.Context,
	tenantPublicID, eventID string,
	delivered []domain.RouteRestriction,
) error {
	for _, restriction := range delivered {
		if _, err := Executor(ctx, r.db).ExecContext(ctx, `
			UPDATE route_restrictions
			SET delivered_closed = $4
			WHERE event_id = $1 AND route_id = $2 AND tenant_public_id = $3`,
			eventID, restriction.RouteID, tenantPublicID, restriction.Closed); err != nil {
			return fmt.Errorf("mark route restriction delivered: %w", err)
		}
	}

	return nil
}
