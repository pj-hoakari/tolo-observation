package db

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

var routeDirectionValues = map[domain.RouteDirection]string{
	domain.RouteDirectionFromTo: "from_to",
	domain.RouteDirectionToFrom: "to_from",
}

type PostgresRouteDirectionRepository struct {
	db *sqlx.DB
}

func NewPostgresRouteDirectionRepository(db *sqlx.DB) *PostgresRouteDirectionRepository {
	return &PostgresRouteDirectionRepository{db: db}
}

type routeDirectionRow struct {
	RouteID        string `db:"route_id"`
	TenantPublicID string `db:"tenant_public_id"`
	Direction      string `db:"direction"`
}

func (r *PostgresRouteDirectionRepository) ListByEvent(
	ctx context.Context,
	eventID string,
) (map[string]domain.RouteDirection, error) {
	var rows []routeDirectionRow

	if err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		SELECT route_id, tenant_public_id, direction
		FROM route_directions
		WHERE event_id = $1`, eventID); err != nil {
		return nil, fmt.Errorf("select route directions: %w", err)
	}

	directions := make(map[string]domain.RouteDirection, len(rows))

	for _, row := range rows {
		if err := tenantctx.VerifyOwnership(ctx, row.TenantPublicID); err != nil {
			return nil, err
		}

		direction, err := storedRouteDirection(row.Direction)
		if err != nil {
			return nil, err
		}

		directions[row.RouteID] = direction
	}

	return directions, nil
}

func storedRouteDirection(value string) (domain.RouteDirection, error) {
	for direction, stored := range routeDirectionValues {
		if stored == value {
			return direction, nil
		}
	}

	return domain.RouteDirectionUnspecified, fmt.Errorf("unknown stored route direction %q", value)
}

func (r *PostgresRouteDirectionRepository) Save(
	ctx context.Context,
	tenantPublicID, eventID, routeID string,
	direction domain.RouteDirection,
) error {
	value, ok := routeDirectionValues[direction]
	if !ok {
		if _, err := Executor(ctx, r.db).ExecContext(ctx, `
			DELETE FROM route_directions
			WHERE event_id = $1 AND route_id = $2 AND tenant_public_id = $3`,
			eventID, routeID, tenantPublicID); err != nil {
			return fmt.Errorf("delete route direction: %w", err)
		}

		return nil
	}

	result, err := Executor(ctx, r.db).ExecContext(ctx, `
		INSERT INTO route_directions (event_id, route_id, tenant_public_id, direction)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (event_id, route_id) DO UPDATE
		SET direction = EXCLUDED.direction, updated_at = now()
		WHERE route_directions.tenant_public_id = EXCLUDED.tenant_public_id`,
		eventID, routeID, tenantPublicID, value)
	if err != nil {
		return fmt.Errorf("upsert route direction: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count upserted route directions: %w", err)
	}

	if affected == 0 {
		return tenantctx.ErrMismatch
	}

	return nil
}
