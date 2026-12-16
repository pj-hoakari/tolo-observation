package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/repository"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

type ToggleDangerFlagInput struct {
	EventID string
	Target  domain.GraphAnchor
	Raised  bool
}

type DangerFlagUseCases interface {
	ToggleDangerFlag(ctx context.Context, input ToggleDangerFlagInput) error
}

type DangerFlagService struct {
	graphs         GraphSupply
	snapshots      repository.SnapshotRepository
	flags          repository.DangerFlagRepository
	maxSnapshotAge time.Duration
	now            func() time.Time
}

func NewDangerFlagService(
	graphs GraphSupply,
	snapshots repository.SnapshotRepository,
	flags repository.DangerFlagRepository,
	maxSnapshotAge time.Duration,
	now func() time.Time,
) *DangerFlagService {
	return &DangerFlagService{graphs: graphs, snapshots: snapshots, flags: flags, maxSnapshotAge: maxSnapshotAge, now: now}
}

func (s *DangerFlagService) ToggleDangerFlag(ctx context.Context, input ToggleDangerFlagInput) error {
	switch {
	case input.EventID == "":
		return domain.ErrEventRequired
	case (input.Target.PointID == "") == (input.Target.RouteID == ""):
		return domain.ErrDangerFlagTargetRequired
	}

	if err := tenantctx.EnsureEvent(ctx, input.EventID); err != nil {
		return err
	}

	tenantPublicID, ok := tenantctx.TenantPublicIDFromContext(ctx)
	if !ok {
		return tenantctx.ErrMissing
	}

	operator, _ := tenantctx.SubjectFromContext(ctx)

	if !input.Raised {
		lowered, err := s.flags.Lower(ctx, tenantPublicID, input.EventID, input.Target, operator, s.now().Truncate(time.Microsecond))
		if err != nil {
			return fmt.Errorf("lower danger flag: %w", err)
		}

		if lowered {
			return nil
		}
	}

	graph, err := s.graphs.CurrentGraph(ctx, input.EventID)
	if err != nil {
		return fmt.Errorf("get current graph: %w", err)
	}

	if err := graphHasTarget(graph, input.Target); err != nil {
		return err
	}

	if !input.Raised {
		return nil
	}

	raisedAt := s.now().Truncate(time.Microsecond)

	snapshot, current, err := s.currentSnapshot(ctx, input.EventID, input.Target, raisedAt)
	if err != nil {
		return err
	}

	var recorded *float64
	if current {
		recorded = domain.DangerFlagCapacity(snapshot, input.Target)
	}

	if err := s.flags.Raise(ctx, tenantPublicID, input.EventID, domain.DangerFlag{
		ID:               0,
		Target:           input.Target,
		RecordedCapacity: recorded,
		RaisedBy:         operator,
		RaisedAt:         raisedAt,
		LoweredAt:        nil,
		UpSentAt:         nil,
		DownSentAt:       nil,
	}); err != nil {
		return fmt.Errorf("raise danger flag: %w", err)
	}

	return nil
}

func (s *DangerFlagService) currentSnapshot(
	ctx context.Context,
	eventID string,
	target domain.GraphAnchor,
	raisedAt time.Time,
) (domain.Snapshot, bool, error) {
	snapshot, err := s.snapshots.LatestSnapshot(ctx, eventID)

	switch {
	case errors.Is(err, repository.ErrSnapshotNotFound):
		return snapshot, false, nil
	case err != nil:
		return snapshot, false, fmt.Errorf("find latest snapshot: %w", err)
	case raisedAt.Sub(snapshot.WindowEnd) > s.maxSnapshotAge:
		return snapshot, false, nil
	}

	sensorSets, err := s.snapshots.ListSensorSets(ctx, eventID)
	if err != nil {
		return snapshot, false, fmt.Errorf("list sensor sets: %w", err)
	}

	return snapshot, !domain.SensorSetChangedAfter(sensorSets, target, snapshot.WindowEnd), nil
}

func graphHasTarget(graph domain.Graph, target domain.GraphAnchor) error {
	if target.RouteID != "" {
		if !slices.ContainsFunc(graph.Routes, func(route domain.Route) bool { return route.ID == target.RouteID }) {
			return domain.ErrRouteNotFound
		}

		return nil
	}

	if !slices.ContainsFunc(graph.Points, func(point domain.Point) bool { return point.ID == target.PointID }) {
		return domain.ErrPointNotFound
	}

	return nil
}
