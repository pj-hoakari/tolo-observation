package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/repository"
)

type PostgresSnapshotRepository struct {
	db *sqlx.DB
}

func NewPostgresSnapshotRepository(db *sqlx.DB) *PostgresSnapshotRepository {
	return &PostgresSnapshotRepository{db: db}
}

type snapshotScores struct {
	Points  []pointScoreJSON   `json:"points"`
	Routes  []routeScoreJSON   `json:"routes"`
	Missing missingAnchorsJSON `json:"missing,omitzero"`
}

type missingAnchorsJSON struct {
	PointIDs []string `json:"points,omitempty"`
	RouteIDs []string `json:"routes,omitempty"`
}

type pointScoreJSON struct {
	PointID        string   `json:"point_id"`
	PeopleScore    *float64 `json:"people_score"`
	OccupancyDelta *float64 `json:"occupancy_delta"`
	Exhaustive     bool     `json:"exhaustive"`
}

type routeScoreJSON struct {
	RouteID         string   `json:"route_id"`
	Forward         float64  `json:"forward"`
	Backward        float64  `json:"backward"`
	ScalarFlow      *float64 `json:"scalar_flow,omitempty"`
	StagnationScore *float64 `json:"stagnation_score"`
	Exhaustive      bool     `json:"exhaustive"`
	SameSensorFlow  bool     `json:"same_sensor_flow"`
}

type snapshotRow struct {
	ID          string    `db:"snapshot_id"`
	EventID     string    `db:"event_id"`
	WindowStart time.Time `db:"window_start"`
	WindowEnd   time.Time `db:"window_end"`
	Scores      []byte    `db:"scores"`
}

func (r *PostgresSnapshotRepository) SaveSnapshot(
	ctx context.Context,
	tenantPublicID string,
	snapshot domain.Snapshot,
) error {
	scores := snapshotScores{
		Points:  make([]pointScoreJSON, 0, len(snapshot.PointScores)),
		Routes:  make([]routeScoreJSON, 0, len(snapshot.RouteScores)),
		Missing: missingAnchorsJSON(snapshot.Missing),
	}

	for _, score := range snapshot.PointScores {
		scores.Points = append(scores.Points, pointScoreJSON(score))
	}

	for _, score := range snapshot.RouteScores {
		scores.Routes = append(scores.Routes, routeScoreJSON(score))
	}

	encoded, err := json.Marshal(scores)
	if err != nil {
		return fmt.Errorf("encode snapshot scores: %w", err)
	}

	return RunInTransaction(ctx, r.db, func(ctx context.Context) error {
		executor := Executor(ctx, r.db)

		_, err := executor.ExecContext(ctx, `
			INSERT INTO snapshots (snapshot_id, tenant_public_id, event_id, window_start, window_end, scores)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			snapshot.ID, tenantPublicID, snapshot.EventID, snapshot.WindowStart, snapshot.WindowEnd, encoded)
		if err != nil {
			return fmt.Errorf("insert snapshot: %w", err)
		}

		for _, score := range snapshot.RouteScores {
			if score.StagnationScore == nil {
				continue
			}

			_, err := executor.ExecContext(ctx, `
				INSERT INTO arc_stagnation_hourly AS h (
					event_id, hour_start, route_id, stagnation_bucket, sample_count, stagnation_sum, first_start, last_end,
					flow_sum, flow_square_sum, flow_stagnation_sum, same_sensor_flow)
				VALUES ($1, date_trunc('hour', $2::timestamptz, 'UTC'), $3, arc_stagnation_bucket($4), 1, $4, $2, $5,
					$6::float8, $6::float8 * $6::float8, $6::float8 * $4, $7)
				ON CONFLICT (event_id, hour_start, route_id, stagnation_bucket, same_sensor_flow) DO UPDATE
				SET sample_count = h.sample_count + 1,
					stagnation_sum = h.stagnation_sum + EXCLUDED.stagnation_sum,
					first_start = LEAST(h.first_start, EXCLUDED.first_start),
					last_end = GREATEST(h.last_end, EXCLUDED.last_end),
					flow_sum = h.flow_sum + EXCLUDED.flow_sum,
					flow_square_sum = h.flow_square_sum + EXCLUDED.flow_square_sum,
					flow_stagnation_sum = h.flow_stagnation_sum + EXCLUDED.flow_stagnation_sum`,
				snapshot.EventID, snapshot.WindowStart, score.RouteID, *score.StagnationScore, snapshot.WindowEnd,
				score.Forward+score.Backward, score.SameSensorFlow)
			if err != nil {
				return fmt.Errorf("upsert arc stagnation: %w", err)
			}

			_, err = executor.ExecContext(ctx, `
				INSERT INTO arc_flow_dwell_hourly AS h (
					event_id, hour_start, route_id, flow_bucket, dwell_bucket, sample_count, first_start, last_end)
				VALUES ($1, date_trunc('hour', $2::timestamptz, 'UTC'), $3, arc_stagnation_bucket($5::float8),
					CASE WHEN $5::float8 > 0 THEN arc_stagnation_bucket($4::float8 / $5::float8) END, 1, $2, $6)
				ON CONFLICT (event_id, hour_start, route_id, flow_bucket, dwell_bucket) DO UPDATE
				SET sample_count = h.sample_count + 1,
					first_start = LEAST(h.first_start, EXCLUDED.first_start),
					last_end = GREATEST(h.last_end, EXCLUDED.last_end)`,
				snapshot.EventID, snapshot.WindowStart, score.RouteID, *score.StagnationScore,
				score.Forward+score.Backward, snapshot.WindowEnd)
			if err != nil {
				return fmt.Errorf("upsert arc flow dwell: %w", err)
			}
		}

		return nil
	})
}

func (r *PostgresSnapshotRepository) LatestSnapshot(ctx context.Context, eventID string) (domain.Snapshot, error) {
	var row snapshotRow

	err := sqlx.GetContext(ctx, Executor(ctx, r.db), &row, `
		SELECT snapshot_id, event_id, window_start, window_end, scores
		FROM snapshots
		WHERE event_id = $1
		ORDER BY id DESC
		LIMIT 1`, eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Snapshot{}, repository.ErrSnapshotNotFound
	}

	if err != nil {
		return domain.Snapshot{}, fmt.Errorf("select snapshot: %w", err)
	}

	return row.snapshot()
}

func (r *PostgresSnapshotRepository) ListSnapshotsEndingAfter(
	ctx context.Context,
	eventID string,
	after time.Time,
) ([]domain.Snapshot, error) {
	var rows []snapshotRow

	err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		SELECT snapshot_id, event_id, window_start, window_end, scores
		FROM snapshots
		WHERE event_id = $1 AND window_end > $2
		ORDER BY window_end, id`, eventID, after)
	if err != nil {
		return nil, fmt.Errorf("select snapshots: %w", err)
	}

	snapshots := make([]domain.Snapshot, 0, len(rows))

	for _, row := range rows {
		snapshot, err := row.snapshot()
		if err != nil {
			return nil, err
		}

		snapshots = append(snapshots, snapshot)
	}

	return snapshots, nil
}

type arcHistoryRow struct {
	RouteID                     string    `db:"route_id"`
	SampleCount                 int       `db:"sample_count"`
	P90Stagnation               float64   `db:"p90_stagnation"`
	StagnationSum               float64   `db:"stagnation_sum"`
	FirstStart                  time.Time `db:"first_start"`
	LastEnd                     time.Time `db:"last_end"`
	FlowSum                     float64   `db:"flow_sum"`
	FlowSquareSum               float64   `db:"flow_square_sum"`
	FlowStagnationSum           float64   `db:"flow_stagnation_sum"`
	SameSensorSampleCount       int       `db:"same_sensor_sample_count"`
	SameSensorStagnationSum     float64   `db:"same_sensor_stagnation_sum"`
	SameSensorFlowSum           float64   `db:"same_sensor_flow_sum"`
	SameSensorFlowSquareSum     float64   `db:"same_sensor_flow_square_sum"`
	SameSensorFlowStagnationSum float64   `db:"same_sensor_flow_stagnation_sum"`
}

func (r *PostgresSnapshotRepository) SummarizeArcHistory(
	ctx context.Context,
	eventID string,
	since time.Time,
) ([]domain.ArcHistory, error) {
	var rows []arcHistoryRow

	err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		WITH buckets AS (
			SELECT h.route_id,
				h.stagnation_bucket,
				sum(h.sample_count) AS sample_count,
				sum(h.stagnation_sum) AS stagnation_sum,
				min(h.first_start) AS first_start,
				max(h.last_end) AS last_end,
				sum(h.flow_sum) AS flow_sum,
				sum(h.flow_square_sum) AS flow_square_sum,
				sum(h.flow_stagnation_sum) AS flow_stagnation_sum,
				coalesce(sum(h.sample_count) FILTER (WHERE h.same_sensor_flow), 0) AS same_sensor_sample_count,
				coalesce(sum(h.stagnation_sum) FILTER (WHERE h.same_sensor_flow), 0) AS same_sensor_stagnation_sum,
				coalesce(sum(h.flow_sum) FILTER (WHERE h.same_sensor_flow), 0) AS same_sensor_flow_sum,
				coalesce(sum(h.flow_square_sum) FILTER (WHERE h.same_sensor_flow), 0) AS same_sensor_flow_square_sum,
				coalesce(sum(h.flow_stagnation_sum) FILTER (WHERE h.same_sensor_flow), 0) AS same_sensor_flow_stagnation_sum
			FROM arc_stagnation_hourly h
			LEFT JOIN anchor_sensor_sets s ON s.event_id = h.event_id AND s.route_id = h.route_id
			WHERE h.event_id = $1 AND h.hour_start >= $2 AND (s.changed_at IS NULL OR h.first_start >= s.changed_at)
			GROUP BY h.route_id, h.stagnation_bucket
		), ranked AS (
			SELECT *,
				sum(sample_count) OVER (PARTITION BY route_id ORDER BY stagnation_bucket) AS cumulative,
				sum(sample_count) OVER (PARTITION BY route_id) AS total
			FROM buckets
		)
		SELECT route_id,
			max(total) AS sample_count,
			min(stagnation_bucket) FILTER (WHERE cumulative >= 0.9 * total) AS p90_stagnation,
			sum(stagnation_sum) AS stagnation_sum,
			min(first_start) AS first_start,
			max(last_end) AS last_end,
			sum(flow_sum) AS flow_sum,
			sum(flow_square_sum) AS flow_square_sum,
			sum(flow_stagnation_sum) AS flow_stagnation_sum,
			sum(same_sensor_sample_count) AS same_sensor_sample_count,
			sum(same_sensor_stagnation_sum) AS same_sensor_stagnation_sum,
			sum(same_sensor_flow_sum) AS same_sensor_flow_sum,
			sum(same_sensor_flow_square_sum) AS same_sensor_flow_square_sum,
			sum(same_sensor_flow_stagnation_sum) AS same_sensor_flow_stagnation_sum
		FROM ranked
		GROUP BY route_id
		ORDER BY route_id`, eventID, since)
	if err != nil {
		return nil, fmt.Errorf("summarize arc history: %w", err)
	}

	flowDwell, err := r.summarizeArcFlowDwell(ctx, eventID, since)
	if err != nil {
		return nil, err
	}

	histories := make([]domain.ArcHistory, 0, len(rows))
	for _, row := range rows {
		histories = append(histories, domain.ArcHistory{
			RouteID:        row.RouteID,
			SampleCount:    row.SampleCount,
			P90Stagnation:  row.P90Stagnation,
			MeanStagnation: row.StagnationSum / float64(row.SampleCount),
			FirstStart:     row.FirstStart,
			LastEnd:        row.LastEnd,
			Flow: domain.FlowRegression{
				SampleCount:       row.SampleCount,
				StagnationSum:     row.StagnationSum,
				FlowSum:           row.FlowSum,
				FlowSquareSum:     row.FlowSquareSum,
				FlowStagnationSum: row.FlowStagnationSum,
			},
			SameSensorFlow: domain.FlowRegression{
				SampleCount:       row.SameSensorSampleCount,
				StagnationSum:     row.SameSensorStagnationSum,
				FlowSum:           row.SameSensorFlowSum,
				FlowSquareSum:     row.SameSensorFlowSquareSum,
				FlowStagnationSum: row.SameSensorFlowStagnationSum,
			},
			FlowDwell: flowDwell[row.RouteID],
		})
	}

	return histories, nil
}

type arcFlowDwellRow struct {
	RouteID          string          `db:"route_id"`
	FlowP90          float64         `db:"flow_p90"`
	FreeFlowDwellMin sql.NullFloat64 `db:"free_flow_dwell_min"`
	FirstStart       time.Time       `db:"first_start"`
	LastEnd          time.Time       `db:"last_end"`
}

func (r *PostgresSnapshotRepository) summarizeArcFlowDwell(
	ctx context.Context,
	eventID string,
	since time.Time,
) (map[string]domain.FlowDwellSummary, error) {
	var rows []arcFlowDwellRow

	err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		WITH cells AS (
			SELECT h.route_id, h.flow_bucket, h.dwell_bucket,
				sum(h.sample_count) AS n,
				min(h.first_start) AS first_start,
				max(h.last_end) AS last_end
			FROM arc_flow_dwell_hourly h
			LEFT JOIN anchor_sensor_sets s ON s.event_id = h.event_id AND s.route_id = h.route_id
			WHERE h.event_id = $1 AND h.hour_start >= $2 AND (s.changed_at IS NULL OR h.first_start >= s.changed_at)
			GROUP BY h.route_id, h.flow_bucket, h.dwell_bucket
		), flows AS (
			SELECT route_id, flow_bucket,
				sum(sum(n)) OVER (PARTITION BY route_id ORDER BY flow_bucket) AS cumulative,
				sum(sum(n)) OVER (PARTITION BY route_id) AS total
			FROM cells
			GROUP BY route_id, flow_bucket
		), quantiles AS (
			SELECT route_id,
				min(flow_bucket) FILTER (WHERE cumulative >= 0.25 * total) AS p25,
				min(flow_bucket) FILTER (WHERE cumulative >= 0.75 * total) AS p75,
				min(flow_bucket) FILTER (WHERE cumulative >= 0.9 * total) AS p90
			FROM flows
			GROUP BY route_id
		), band AS (
			SELECT c.route_id, c.dwell_bucket,
				sum(sum(c.n)) OVER (PARTITION BY c.route_id ORDER BY c.dwell_bucket) AS cumulative,
				sum(sum(c.n)) OVER (PARTITION BY c.route_id) AS total
			FROM cells c
			JOIN quantiles q ON q.route_id = c.route_id
			WHERE c.dwell_bucket IS NOT NULL AND c.flow_bucket BETWEEN q.p25 AND q.p75
			GROUP BY c.route_id, c.dwell_bucket
		), dwell AS (
			SELECT route_id, min(dwell_bucket) FILTER (WHERE cumulative >= 0.5 * total) AS free_flow_dwell_min
			FROM band
			GROUP BY route_id
		), spans AS (
			SELECT route_id, min(first_start) AS first_start, max(last_end) AS last_end
			FROM cells
			GROUP BY route_id
		)
		SELECT q.route_id, q.p90 AS flow_p90, d.free_flow_dwell_min, s.first_start, s.last_end
		FROM quantiles q
		JOIN spans s ON s.route_id = q.route_id
		LEFT JOIN dwell d ON d.route_id = q.route_id`, eventID, since)
	if err != nil {
		return nil, fmt.Errorf("summarize arc flow dwell: %w", err)
	}

	summaries := make(map[string]domain.FlowDwellSummary, len(rows))
	for _, row := range rows {
		summary := domain.FlowDwellSummary{
			FlowP90:          row.FlowP90,
			FreeFlowDwellMin: nil,
			Span:             row.LastEnd.Sub(row.FirstStart),
		}

		if row.FreeFlowDwellMin.Valid {
			summary.FreeFlowDwellMin = &row.FreeFlowDwellMin.Float64
		}

		summaries[row.RouteID] = summary
	}

	return summaries, nil
}

func (r *PostgresSnapshotRepository) EarliestSnapshotStart(ctx context.Context, eventID string) (time.Time, error) {
	var earliest sql.NullTime

	err := sqlx.GetContext(ctx, Executor(ctx, r.db), &earliest, `
		SELECT min(window_start) FROM snapshots WHERE event_id = $1`, eventID)
	if err != nil {
		return time.Time{}, fmt.Errorf("select earliest snapshot start: %w", err)
	}

	if !earliest.Valid {
		return time.Time{}, repository.ErrSnapshotNotFound
	}

	return earliest.Time, nil
}

func (row snapshotRow) snapshot() (domain.Snapshot, error) {
	var scores snapshotScores
	if err := json.Unmarshal(row.Scores, &scores); err != nil {
		return domain.Snapshot{}, fmt.Errorf("decode snapshot scores: %w", err)
	}

	snapshot := domain.Snapshot{
		ID:          row.ID,
		EventID:     row.EventID,
		WindowStart: row.WindowStart,
		WindowEnd:   row.WindowEnd,
		PointScores: make([]domain.PointScore, 0, len(scores.Points)),
		RouteScores: make([]domain.RouteScore, 0, len(scores.Routes)),
		Missing:     domain.MissingAnchors(scores.Missing),
		Resolutions: nil,
	}

	for _, score := range scores.Points {
		snapshot.PointScores = append(snapshot.PointScores, domain.PointScore(score))
	}

	for _, score := range scores.Routes {
		snapshot.RouteScores = append(snapshot.RouteScores, domain.RouteScore(score))
	}

	return snapshot, nil
}

type optimizationOutcomeRow struct {
	SnapshotID         string    `db:"snapshot_id"`
	ServerTime         time.Time `db:"server_time"`
	GraphRevisionID    string    `db:"graph_revision_id"`
	Verdict            string    `db:"verdict"`
	DetectionState     []byte    `db:"detection_state"`
	OptimizationResult []byte    `db:"optimization_result"`
	FeedbackValues     []byte    `db:"feedback_values"`
	Diagnostics        []byte    `db:"diagnostics"`
}

func (r *PostgresSnapshotRepository) SaveOptimizationOutcome(
	ctx context.Context,
	eventID string,
	previous *domain.OptimizationOutcome,
	outcome domain.OptimizationOutcome,
) error {
	var previousSnapshotID *string
	if previous != nil {
		previousSnapshotID = &previous.SnapshotID
	}

	return RunInTransaction(ctx, r.db, func(ctx context.Context) error {
		if _, err := Executor(ctx, r.db).ExecContext(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended('optimization_results:' || $1, 0))`, eventID); err != nil {
			return fmt.Errorf("lock optimization results: %w", err)
		}

		result, err := Executor(ctx, r.db).ExecContext(ctx, `
			INSERT INTO optimization_results (event_id, snapshot_id, verdict, detection_state, optimization_result, feedback_values, diagnostics, graph_revision_id)
			SELECT $1, $2, $3, $4, $5, $6, $7, $9
			WHERE (
				SELECT snapshot_id FROM optimization_results WHERE event_id = $1 ORDER BY id DESC LIMIT 1
			) IS NOT DISTINCT FROM $8::text`,
			eventID, outcome.SnapshotID, outcome.Verdict, outcome.DetectionState, nullableJSON(outcome.OptimizationResult),
			nullableJSON(outcome.FeedbackValues), nullableJSON(outcome.Diagnostics), previousSnapshotID, outcome.GraphRevisionID)
		if err != nil {
			return fmt.Errorf("insert optimization result: %w", err)
		}

		inserted, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("count inserted optimization results: %w", err)
		}

		if inserted == 0 {
			return repository.ErrOptimizationOutcomeOutdated
		}

		return nil
	})
}

func (r *PostgresSnapshotRepository) LatestOptimizationOutcome(
	ctx context.Context,
	eventID string,
) (domain.OptimizationOutcome, error) {
	return r.latestOutcome(ctx, eventID, "")
}

func (r *PostgresSnapshotRepository) LatestOptimizedOutcome(
	ctx context.Context,
	eventID string,
) (domain.OptimizationOutcome, error) {
	return r.latestOutcome(ctx, eventID, "AND o.verdict = '"+domain.VerdictOptimized+"'")
}

func (r *PostgresSnapshotRepository) latestOutcome(
	ctx context.Context,
	eventID string,
	verdictFilter string,
) (domain.OptimizationOutcome, error) {
	var row optimizationOutcomeRow

	err := sqlx.GetContext(ctx, Executor(ctx, r.db), &row, `
		SELECT o.snapshot_id, COALESCE(o.graph_revision_id, '') AS graph_revision_id, s.window_end AS server_time, o.verdict, o.detection_state, o.optimization_result, o.feedback_values, o.diagnostics
		FROM optimization_results o
		JOIN snapshots s ON s.snapshot_id = o.snapshot_id
		WHERE o.event_id = $1 `+verdictFilter+`
		ORDER BY o.id DESC
		LIMIT 1`, eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.OptimizationOutcome{}, repository.ErrOptimizationOutcomeMissing
	}

	if err != nil {
		return domain.OptimizationOutcome{}, fmt.Errorf("select optimization result: %w", err)
	}

	return domain.OptimizationOutcome{
		SnapshotID:         row.SnapshotID,
		GraphRevisionID:    row.GraphRevisionID,
		ServerTime:         row.ServerTime,
		Verdict:            row.Verdict,
		DetectionState:     row.DetectionState,
		OptimizationResult: row.OptimizationResult,
		FeedbackValues:     row.FeedbackValues,
		Diagnostics:        row.Diagnostics,
		StagnationWatches:  nil,
	}, nil
}

type sensorSetRow struct {
	PointID             string     `db:"point_id"`
	RouteID             string     `db:"route_id"`
	ObservationPointIDs []byte     `db:"observation_point_ids"`
	ChangedAt           *time.Time `db:"changed_at"`
}

func (r *PostgresSnapshotRepository) ListSensorSets(ctx context.Context, eventID string) ([]domain.SensorSet, error) {
	var rows []sensorSetRow

	err := sqlx.SelectContext(ctx, Executor(ctx, r.db), &rows, `
		SELECT point_id, route_id, observation_point_ids, changed_at
		FROM anchor_sensor_sets
		WHERE event_id = $1
		ORDER BY point_id, route_id`, eventID)
	if err != nil {
		return nil, fmt.Errorf("select sensor sets: %w", err)
	}

	sets := make([]domain.SensorSet, 0, len(rows))

	for _, row := range rows {
		set := domain.SensorSet{
			Anchor:              domain.GraphAnchor{PointID: row.PointID, RouteID: row.RouteID},
			ObservationPointIDs: nil,
			ChangedAt:           time.Time{},
		}

		if err := json.Unmarshal(row.ObservationPointIDs, &set.ObservationPointIDs); err != nil {
			return nil, fmt.Errorf("decode sensor set: %w", err)
		}

		if row.ChangedAt != nil {
			set.ChangedAt = *row.ChangedAt
		}

		sets = append(sets, set)
	}

	return sets, nil
}

func (r *PostgresSnapshotRepository) SaveSensorSets(ctx context.Context, eventID string, sets []domain.SensorSet) error {
	return RunInTransaction(ctx, r.db, func(ctx context.Context) error {
		for _, set := range sets {
			ids, err := json.Marshal(set.ObservationPointIDs)
			if err != nil {
				return fmt.Errorf("encode sensor set: %w", err)
			}

			var changedAt *time.Time
			if !set.ChangedAt.IsZero() {
				changedAt = &set.ChangedAt
			}

			_, err = Executor(ctx, r.db).ExecContext(ctx, `
				INSERT INTO anchor_sensor_sets (event_id, point_id, route_id, observation_point_ids, changed_at)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (event_id, point_id, route_id) DO UPDATE
				SET observation_point_ids = EXCLUDED.observation_point_ids, changed_at = EXCLUDED.changed_at`,
				eventID, set.Anchor.PointID, set.Anchor.RouteID, ids, changedAt)
			if err != nil {
				return fmt.Errorf("upsert sensor set: %w", err)
			}
		}

		return nil
	})
}

func nullableJSON(value []byte) any {
	if value == nil {
		return nil
	}

	return value
}
