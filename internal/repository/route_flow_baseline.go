package repository

import (
	"context"
	"time"
)

type RouteFlowBaselineRepository interface {
	FreezeFlowP90s(ctx context.Context, tenantPublicID, eventID string, flowP90s map[string]float64) error
	ListFlowP90s(ctx context.Context, eventID string) (map[string]float64, error)
	// AddQueuedThroughputs は、停滞警戒が続いていたサイクルの通過量を容量の標本として記録する（ADR-0178）。
	AddQueuedThroughputs(ctx context.Context, tenantPublicID, eventID string, observedAt time.Time, samples map[string]float64) error
	ListQueuedThroughputs(ctx context.Context, eventID string) (map[string][]float64, error)
	// Discard は、ルートの流量の自己 P90 と通過量の標本を捨てる。
	Discard(ctx context.Context, tenantPublicID, eventID, routeID string) error
}
