package domain

import "time"

const (
	MinArcHistorySpan     = 4 * time.Hour
	historyCapacityFactor = 2
)

type RouteCapacitySource int

const (
	RouteCapacitySourceUnknown RouteCapacitySource = iota
	RouteCapacitySourceEntered
	RouteCapacitySourceDangerFlag
	RouteCapacitySourceHistory
)

type RouteCapacity struct {
	Value  *float64
	Source RouteCapacitySource
}

func (r Route) TakesCapacityHint() bool {
	return !r.OneWay && r.DirectionChangeable
}

func (h ArcHistory) EstablishedFlowP90() (float64, bool) {
	return h.FlowDwell.FlowP90, h.FlowDwell.Span >= MinArcHistorySpan
}

func ResolveRouteCapacities(routes []Route, flags []DangerFlag, flowP90s map[string]float64) map[string]RouteCapacity {
	dangerFlows := map[string]float64{}

	for _, flag := range flags {
		recorded := flag.RecordedCapacity
		if flag.Target.RouteID == "" || recorded == nil || *recorded <= 0 {
			continue
		}

		if smallest, ok := dangerFlows[flag.Target.RouteID]; !ok || *recorded < smallest {
			dangerFlows[flag.Target.RouteID] = *recorded
		}
	}

	capacities := make(map[string]RouteCapacity, len(routes))

	for _, route := range routes {
		danger, reported := dangerFlows[route.ID]
		flowP90, established := flowP90s[route.ID]

		switch {
		case route.CapacityHint != nil:
			capacities[route.ID] = RouteCapacity{Value: route.CapacityHint, Source: RouteCapacitySourceEntered}
		case reported:
			capacities[route.ID] = RouteCapacity{Value: &danger, Source: RouteCapacitySourceDangerFlag}
		case established && flowP90 > 0:
			capacity := historyCapacityFactor * flowP90
			capacities[route.ID] = RouteCapacity{Value: &capacity, Source: RouteCapacitySourceHistory}
		default:
			capacities[route.ID] = RouteCapacity{Value: nil, Source: RouteCapacitySourceUnknown}
		}
	}

	return capacities
}
