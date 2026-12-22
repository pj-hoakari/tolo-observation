package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/repository"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

var ErrGraphNotPublished = errors.New("graph is not published")

type EventOverview struct {
	Snapshot       *domain.Snapshot
	Latest         *domain.OptimizationOutcome
	LastOptimized  *domain.OptimizationOutcome
	DangerFlags    []domain.DangerFlag
	RouteControls  []RouteControl
	GraphAvailable bool
}

type RouteControl struct {
	Route       domain.Route
	Direction   domain.RouteDirection
	Capacity    domain.RouteCapacity
	Restriction *domain.RouteRestriction
}

type StatusQueryUseCases interface {
	GetEventOverview(ctx context.Context, eventID string) (EventOverview, error)
	GetGuestSnapshot(ctx context.Context, eventID string) (domain.GuestStatus, error)
}

type StatusQueryService struct {
	snapshots     repository.SnapshotRepository
	guestStatuses repository.GuestStatusRepository
	dangerFlags   repository.DangerFlagRepository
	graphs        GraphSupply
	directions    repository.RouteDirectionRepository
	baselines     repository.RouteFlowBaselineRepository
	restrictions  repository.RouteRestrictionRepository
}

func NewStatusQueryService(
	snapshots repository.SnapshotRepository,
	guestStatuses repository.GuestStatusRepository,
	dangerFlags repository.DangerFlagRepository,
	graphs GraphSupply,
	directions repository.RouteDirectionRepository,
	baselines repository.RouteFlowBaselineRepository,
	restrictions repository.RouteRestrictionRepository,
) *StatusQueryService {
	return &StatusQueryService{
		snapshots:     snapshots,
		guestStatuses: guestStatuses,
		dangerFlags:   dangerFlags,
		graphs:        graphs,
		directions:    directions,
		baselines:     baselines,
		restrictions:  restrictions,
	}
}

func (s *StatusQueryService) GetEventOverview(ctx context.Context, eventID string) (EventOverview, error) {
	if err := tenantctx.EnsureEvent(ctx, eventID); err != nil {
		return EventOverview{}, err
	}

	flags, err := s.dangerFlags.ListByEvent(ctx, eventID)
	if err != nil {
		return EventOverview{}, fmt.Errorf("list danger flags: %w", err)
	}

	controls, graphAvailable, err := s.routeControls(ctx, eventID, flags)
	if err != nil {
		return EventOverview{}, err
	}

	overview := EventOverview{
		Snapshot:       nil,
		Latest:         nil,
		LastOptimized:  nil,
		DangerFlags:    slices.DeleteFunc(slices.Clone(flags), func(flag domain.DangerFlag) bool { return flag.LoweredAt != nil }),
		RouteControls:  controls,
		GraphAvailable: graphAvailable,
	}

	snapshot, err := s.snapshots.LatestSnapshot(ctx, eventID)
	if errors.Is(err, repository.ErrSnapshotNotFound) {
		return overview, nil
	}

	if err != nil {
		return EventOverview{}, fmt.Errorf("find latest snapshot: %w", err)
	}

	overview.Snapshot = &snapshot

	latest, err := s.snapshots.LatestOptimizationOutcome(ctx, eventID)
	switch {
	case errors.Is(err, repository.ErrOptimizationOutcomeMissing):
		return overview, nil
	case err != nil:
		return EventOverview{}, fmt.Errorf("find latest optimization outcome: %w", err)
	}

	overview.Latest = &latest

	lastOptimized, err := s.snapshots.LatestOptimizedOutcome(ctx, eventID)
	switch {
	case errors.Is(err, repository.ErrOptimizationOutcomeMissing):
		return overview, nil
	case err != nil:
		return EventOverview{}, fmt.Errorf("find latest optimized outcome: %w", err)
	}

	overview.LastOptimized = &lastOptimized

	return overview, nil
}

func (s *StatusQueryService) routeControls(
	ctx context.Context,
	eventID string,
	flags []domain.DangerFlag,
) ([]RouteControl, bool, error) {
	graph, err := s.graphs.CurrentGraph(ctx, eventID)

	switch {
	case errors.Is(err, ErrGraphNotPublished):
		return nil, false, nil
	case err != nil:
		slog.WarnContext(ctx, "route controls omitted: current graph unavailable", "event_id", eventID, "error", err)

		return nil, false, nil
	}

	directions, err := s.directions.ListByEvent(ctx, eventID)
	if err != nil {
		return nil, false, fmt.Errorf("list route directions: %w", err)
	}

	flowP90s, err := s.baselines.ListFlowP90s(ctx, eventID)
	if err != nil {
		return nil, false, fmt.Errorf("list route flow p90: %w", err)
	}

	restrictions, err := s.restrictions.ListByEvent(ctx, eventID)
	if err != nil {
		return nil, false, fmt.Errorf("list route restrictions: %w", err)
	}

	restrictionsByRoute := make(map[string]domain.RouteRestriction, len(restrictions))
	for _, restriction := range restrictions {
		restrictionsByRoute[restriction.RouteID] = restriction
	}

	queuedThroughputs, err := s.baselines.ListQueuedThroughputs(ctx, eventID)
	if err != nil {
		return nil, false, fmt.Errorf("list route queued throughputs: %w", err)
	}

	capacities := domain.ResolveRouteCapacities(graph.Routes, flags, flowP90s, queuedThroughputs)
	controls := make([]RouteControl, 0, len(graph.Routes))

	for _, route := range graph.Routes {
		control := RouteControl{
			Route:       route,
			Direction:   domain.RouteDirectionBothWays,
			Capacity:    capacities[route.ID],
			Restriction: nil,
		}

		if restriction, stored := restrictionsByRoute[route.ID]; stored {
			control.Restriction = &restriction
		}

		switch direction, stored := directions[route.ID]; {
		case route.OneWay:
			control.Direction = domain.RouteDirectionFromTo
		case stored:
			control.Direction = direction
		}

		controls = append(controls, control)
	}

	return controls, true, nil
}

func (s *StatusQueryService) GetGuestSnapshot(ctx context.Context, eventID string) (domain.GuestStatus, error) {
	if err := tenantctx.EnsureEvent(ctx, eventID); err != nil {
		return domain.GuestStatus{}, err
	}

	status, err := s.guestStatuses.LatestGuestStatus(ctx, eventID)
	if err != nil {
		return domain.GuestStatus{}, fmt.Errorf("find latest guest status: %w", err)
	}

	return status, nil
}
