package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

type PostgresRouteFlowBaselineRepository struct {
	db *sqlx.DB
}

func NewPostgresRouteFlowBaselineRepository(db *sqlx.DB) *PostgresRouteFlowBaselineRepository {
	return &PostgresRouteFlowBaselineRepository{db: db}
}

func (r *PostgresRouteFlowBaselineRepository) FreezeFlowP90s(
	ctx context.Context,
	tenantPublicID, eventID string,
	flowP90s map[string]float64,
) error {
	for routeID, flowP90 := range flowP90s {
		if _, err := Executor(ctx, r.db).ExecContext(ctx, `
			INSERT INTO route_flow_baselines (event_id, route_id, tenant_public_id, flow_p90)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (event_id, route_id) DO NOTHING`,
			eventID, routeID, tenantPublicID, flowP90); err != nil {
			return fmt.Errorf("insert route flow baseline: %w", err)
		}
	}

	return nil
}

type routeFlowBaselineRow struct {
	RouteID        string  `db:"route_id"`
	TenantPublicID string  `db:"tenant_public_id"`
	FlowP90        float64 `db:"flow_p90"`
}

func (r *PostgresRouteFlowBaselineRepository) ListFlowP90s(ctx context.Context, eventID string) (map[string]float64, error) {
	var rows []routeFlowBaselineRow

	if err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		SELECT route_id, tenant_public_id, flow_p90
		FROM route_flow_baselines
		WHERE event_id = $1`, eventID); err != nil {
		return nil, fmt.Errorf("select route flow baselines: %w", err)
	}

	flowP90s := make(map[string]float64, len(rows))

	for _, row := range rows {
		if err := tenantctx.VerifyOwnership(ctx, row.TenantPublicID); err != nil {
			return nil, err
		}

		flowP90s[row.RouteID] = row.FlowP90
	}

	return flowP90s, nil
}

func (r *PostgresRouteFlowBaselineRepository) AddQueuedThroughputs(
	ctx context.Context,
	tenantPublicID, eventID string,
	observedAt time.Time,
	samples map[string]float64,
) error {
	for routeID, flow := range samples {
		if _, err := Executor(ctx, r.db).ExecContext(ctx, `
			INSERT INTO route_queued_throughputs (event_id, route_id, tenant_public_id, observed_at, flow)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (event_id, route_id, observed_at) DO NOTHING`,
			eventID, routeID, tenantPublicID, observedAt, flow); err != nil {
			return fmt.Errorf("insert route queued throughput: %w", err)
		}
	}

	return nil
}

type routeQueuedThroughputRow struct {
	RouteID        string  `db:"route_id"`
	TenantPublicID string  `db:"tenant_public_id"`
	Flow           float64 `db:"flow"`
}

func (r *PostgresRouteFlowBaselineRepository) ListQueuedThroughputs(ctx context.Context, eventID string) (map[string][]float64, error) {
	var rows []routeQueuedThroughputRow

	if err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		SELECT route_id, tenant_public_id, flow
		FROM route_queued_throughputs
		WHERE event_id = $1
		ORDER BY route_id, observed_at`, eventID); err != nil {
		return nil, fmt.Errorf("select route queued throughputs: %w", err)
	}

	samples := map[string][]float64{}

	for _, row := range rows {
		if err := tenantctx.VerifyOwnership(ctx, row.TenantPublicID); err != nil {
			return nil, err
		}

		samples[row.RouteID] = append(samples[row.RouteID], row.Flow)
	}

	return samples, nil
}

func (r *PostgresRouteFlowBaselineRepository) Discard(ctx context.Context, tenantPublicID, eventID, routeID string) error {
	if _, err := Executor(ctx, r.db).ExecContext(ctx, `
		DELETE FROM route_flow_baselines
		WHERE event_id = $1 AND route_id = $2 AND tenant_public_id = $3`,
		eventID, routeID, tenantPublicID); err != nil {
		return fmt.Errorf("delete route flow baseline: %w", err)
	}

	if _, err := Executor(ctx, r.db).ExecContext(ctx, `
		DELETE FROM route_queued_throughputs
		WHERE event_id = $1 AND route_id = $2 AND tenant_public_id = $3`,
		eventID, routeID, tenantPublicID); err != nil {
		return fmt.Errorf("delete route queued throughputs: %w", err)
	}

	return nil
}
