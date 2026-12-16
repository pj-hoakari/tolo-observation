package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

type PostgresDangerFlagRepository struct {
	db *sqlx.DB
}

func NewPostgresDangerFlagRepository(db *sqlx.DB) *PostgresDangerFlagRepository {
	return &PostgresDangerFlagRepository{db: db}
}

type dangerFlagRow struct {
	ID               int64           `db:"id"`
	PointID          string          `db:"point_id"`
	RouteID          string          `db:"route_id"`
	TenantPublicID   string          `db:"tenant_public_id"`
	RecordedCapacity sql.NullFloat64 `db:"recorded_capacity"`
	RaisedBy         string          `db:"raised_by"`
	RaisedAt         time.Time       `db:"raised_at"`
	LoweredAt        sql.NullTime    `db:"lowered_at"`
	UpSentAt         sql.NullTime    `db:"up_sent_at"`
	DownSentAt       sql.NullTime    `db:"down_sent_at"`
}

func (r *PostgresDangerFlagRepository) ListByEvent(ctx context.Context, eventID string) ([]domain.DangerFlag, error) {
	var rows []dangerFlagRow

	if err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		SELECT id, point_id, route_id, tenant_public_id, recorded_capacity, raised_by, raised_at, lowered_at, up_sent_at, down_sent_at
		FROM danger_flags
		WHERE event_id = $1
		ORDER BY raised_at, id`, eventID); err != nil {
		return nil, fmt.Errorf("select danger flags: %w", err)
	}

	flags := make([]domain.DangerFlag, 0, len(rows))

	for _, row := range rows {
		if err := tenantctx.VerifyOwnership(ctx, row.TenantPublicID); err != nil {
			return nil, err
		}

		flag := domain.DangerFlag{
			ID:               row.ID,
			Target:           domain.GraphAnchor{PointID: row.PointID, RouteID: row.RouteID},
			RecordedCapacity: nil,
			RaisedBy:         row.RaisedBy,
			RaisedAt:         row.RaisedAt,
			LoweredAt:        nil,
			UpSentAt:         nil,
			DownSentAt:       nil,
		}

		if row.RecordedCapacity.Valid {
			flag.RecordedCapacity = &row.RecordedCapacity.Float64
		}

		if row.LoweredAt.Valid {
			flag.LoweredAt = &row.LoweredAt.Time
		}

		if row.UpSentAt.Valid {
			flag.UpSentAt = &row.UpSentAt.Time
		}

		if row.DownSentAt.Valid {
			flag.DownSentAt = &row.DownSentAt.Time
		}

		flags = append(flags, flag)
	}

	return flags, nil
}

func (r *PostgresDangerFlagRepository) Raise(
	ctx context.Context,
	tenantPublicID, eventID string,
	flag domain.DangerFlag,
) error {
	if _, err := Executor(ctx, r.db).ExecContext(ctx, `
		INSERT INTO danger_flags (event_id, point_id, route_id, tenant_public_id, recorded_capacity, raised_by, raised_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (event_id, point_id, route_id) WHERE lowered_at IS NULL DO NOTHING`,
		eventID, flag.Target.PointID, flag.Target.RouteID, tenantPublicID, flag.RecordedCapacity, flag.RaisedBy, flag.RaisedAt); err != nil {
		return fmt.Errorf("insert danger flag: %w", err)
	}

	return nil
}

func (r *PostgresDangerFlagRepository) Lower(
	ctx context.Context,
	tenantPublicID, eventID string,
	target domain.GraphAnchor,
	loweredBy string,
	loweredAt time.Time,
) (bool, error) {
	result, err := Executor(ctx, r.db).ExecContext(ctx, `
		UPDATE danger_flags
		SET lowered_by = $5, lowered_at = $6
		WHERE event_id = $1 AND point_id = $2 AND route_id = $3 AND tenant_public_id = $4 AND lowered_at IS NULL`,
		eventID, target.PointID, target.RouteID, tenantPublicID, loweredBy, loweredAt)
	if err != nil {
		return false, fmt.Errorf("lower danger flag: %w", err)
	}

	lowered, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count lowered danger flags: %w", err)
	}

	return lowered > 0, nil
}

func (r *PostgresDangerFlagRepository) MarkTogglesSent(
	ctx context.Context,
	tenantPublicID, eventID string,
	toggles []domain.DangerFlagToggle,
	sentAt time.Time,
) error {
	for _, toggle := range toggles {
		column := "down_sent_at"
		if toggle.Raised {
			column = "up_sent_at"
		}

		if _, err := Executor(ctx, r.db).ExecContext(ctx, `
			UPDATE danger_flags
			SET `+column+` = $4
			WHERE id = $1 AND event_id = $2 AND tenant_public_id = $3 AND `+column+` IS NULL`,
			toggle.FlagID, eventID, tenantPublicID, sentAt); err != nil {
			return fmt.Errorf("mark danger flag toggle sent: %w", err)
		}
	}

	return nil
}

func (r *PostgresDangerFlagRepository) DiscardRouteRecordings(
	ctx context.Context,
	tenantPublicID, eventID, routeID string,
	raisedUntil time.Time,
) error {
	if _, err := Executor(ctx, r.db).ExecContext(ctx, `
		UPDATE danger_flags
		SET recorded_capacity = NULL
		WHERE event_id = $1 AND route_id = $2 AND tenant_public_id = $3 AND raised_at <= $4`,
		eventID, routeID, tenantPublicID, raisedUntil); err != nil {
		return fmt.Errorf("discard danger flag recordings: %w", err)
	}

	return nil
}
