package application

import (
	"context"
	"fmt"
	"slices"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/repository"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

type SetRouteDirectionInput struct {
	EventID   string
	RouteID   string
	Direction domain.RouteDirection
}

type RouteDirectionUseCases interface {
	SetRouteDirection(ctx context.Context, input SetRouteDirectionInput) error
}

type RouteDirectionService struct {
	graphs     GraphSupply
	directions repository.RouteDirectionRepository
}

func NewRouteDirectionService(graphs GraphSupply, directions repository.RouteDirectionRepository) *RouteDirectionService {
	return &RouteDirectionService{graphs: graphs, directions: directions}
}

func (s *RouteDirectionService) SetRouteDirection(ctx context.Context, input SetRouteDirectionInput) error {
	switch {
	case input.EventID == "":
		return domain.ErrEventRequired
	case input.RouteID == "":
		return domain.ErrRouteRequired
	case input.Direction == domain.RouteDirectionUnspecified:
		return domain.ErrRouteDirectionRequired
	}

	if err := tenantctx.EnsureEvent(ctx, input.EventID); err != nil {
		return err
	}

	tenantPublicID, ok := tenantctx.TenantPublicIDFromContext(ctx)
	if !ok {
		return tenantctx.ErrMissing
	}

	graph, err := s.graphs.CurrentGraph(ctx, input.EventID)
	if err != nil {
		return fmt.Errorf("get current graph: %w", err)
	}

	index := slices.IndexFunc(graph.Routes, func(route domain.Route) bool { return route.ID == input.RouteID })
	if index < 0 {
		return domain.ErrRouteNotFound
	}

	if graph.Routes[index].OneWay && input.Direction != domain.RouteDirectionBothWays {
		return domain.ErrRouteAuthoredOneWay
	}

	if err := s.directions.Save(ctx, tenantPublicID, input.EventID, input.RouteID, input.Direction); err != nil {
		return fmt.Errorf("save route direction: %w", err)
	}

	return nil
}
