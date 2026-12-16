package repository

import "context"

type RouteFlowBaselineRepository interface {
	FreezeFlowP90s(ctx context.Context, tenantPublicID, eventID string, flowP90s map[string]float64) error
	ListFlowP90s(ctx context.Context, eventID string) (map[string]float64, error)
	Discard(ctx context.Context, tenantPublicID, eventID, routeID string) error
}
