package application

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/repository"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

type SetRouteRestrictionInput struct {
	EventID string
	RouteID string
	Closed  bool
}

type RouteRestrictionUseCases interface {
	SetRouteRestriction(ctx context.Context, input SetRouteRestrictionInput) error
}

type RouteRestrictionService struct {
	graphs       GraphSupply
	restrictions repository.RouteRestrictionRepository
	now          func() time.Time
}

func NewRouteRestrictionService(
	graphs GraphSupply,
	restrictions repository.RouteRestrictionRepository,
	now func() time.Time,
) *RouteRestrictionService {
	return &RouteRestrictionService{graphs: graphs, restrictions: restrictions, now: now}
}

func (s *RouteRestrictionService) SetRouteRestriction(ctx context.Context, input SetRouteRestrictionInput) error {
	switch {
	case input.EventID == "":
		return domain.ErrEventRequired
	case input.RouteID == "":
		return domain.ErrRouteRequired
	}

	if err := tenantctx.EnsureEvent(ctx, input.EventID); err != nil {
		return err
	}

	tenantPublicID, ok := tenantctx.TenantPublicIDFromContext(ctx)
	if !ok {
		return tenantctx.ErrMissing
	}

	operator, _ := tenantctx.SubjectFromContext(ctx)
	operatedAt := s.now().Truncate(time.Microsecond)

	if !input.Closed {
		if err := s.restrictions.Reopen(ctx, tenantPublicID, input.EventID, input.RouteID, operator, operatedAt); err != nil {
			return fmt.Errorf("reopen route: %w", err)
		}

		return nil
	}

	graph, err := s.graphs.CurrentGraph(ctx, input.EventID)
	if err != nil {
		return fmt.Errorf("get current graph: %w", err)
	}

	if !slices.ContainsFunc(graph.Routes, func(route domain.Route) bool { return route.ID == input.RouteID }) {
		return domain.ErrRouteNotFound
	}

	if err := s.restrictions.Close(ctx, tenantPublicID, input.EventID, input.RouteID, operator, operatedAt); err != nil {
		return fmt.Errorf("close route: %w", err)
	}

	return nil
}
