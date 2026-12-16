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
	graphs    GraphSupply
	snapshots repository.SnapshotRepository
	flags     repository.DangerFlagRepository
	now       func() time.Time
}

func NewDangerFlagService(
	graphs GraphSupply,
	snapshots repository.SnapshotRepository,
	flags repository.DangerFlagRepository,
	now func() time.Time,
) *DangerFlagService {
	return &DangerFlagService{graphs: graphs, snapshots: snapshots, flags: flags, now: now}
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

	var recorded *float64

	snapshot, err := s.snapshots.LatestSnapshot(ctx, input.EventID)

	switch {
	case err == nil:
		recorded = domain.DangerFlagCapacity(snapshot, input.Target)
	case !errors.Is(err, repository.ErrSnapshotNotFound):
		return fmt.Errorf("find latest snapshot: %w", err)
	}

	if err := s.flags.Raise(ctx, tenantPublicID, input.EventID, domain.DangerFlag{
		Target:           input.Target,
		RecordedCapacity: recorded,
		RaisedBy:         operator,
		RaisedAt:         s.now().Truncate(time.Microsecond),
		LoweredAt:        nil,
	}); err != nil {
		return fmt.Errorf("raise danger flag: %w", err)
	}

	return nil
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
