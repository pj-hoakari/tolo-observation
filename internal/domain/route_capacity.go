package domain

import (
	"slices"
	"time"
)

const (
	MinArcHistorySpan     = 4 * time.Hour
	historyCapacityFactor = 2

	// QueuedWatchHold は、通過量を容量の標本として記録するまでに停滞警戒が続いている長さ（ADR-0178）。
	// 列ができる前に計測の揺れで立った警戒の通過量（平常の流量）を拾わないためのもの。
	QueuedWatchHold = 2 * time.Minute
	// queuedThroughputMinSamples は、通過量から容量を求めるのに要る標本の数。
	queuedThroughputMinSamples = 3
)

type RouteCapacitySource int

const (
	RouteCapacitySourceUnknown RouteCapacitySource = iota
	RouteCapacitySourceEntered
	RouteCapacitySourceDangerFlag
	RouteCapacitySourceHistory
	RouteCapacitySourceQueuedThroughput
)

type RouteCapacity struct {
	Value  *float64
	Source RouteCapacitySource
}

func (h ArcHistory) EstablishedFlowP90() (float64, bool) {
	return h.FlowDwell.FlowP90, h.FlowDwell.Span >= MinArcHistorySpan
}

// ResolveRouteCapacities は、Flow Control へ送る容量ヒントをルートごとに決める（ADR-0172、ADR-0178）。
// どのルートも、グラフで入れた値、危険フラグを立てたときの流量の最小の順に取る。
// どちらもないとき、方向変更可のルートはイベントで最初に得た流量の自己 P90 の 2 倍、
// 方向変更可でないルートは停滞警戒が続いていたサイクルの通過量の中央値（標本 3 つ以上）とする。
func ResolveRouteCapacities(
	routes []Route,
	flags []DangerFlag,
	flowP90s map[string]float64,
	queuedThroughputs map[string][]float64,
) map[string]RouteCapacity {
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
		queued, estimated := queuedThroughputCapacity(queuedThroughputs[route.ID])

		switch {
		case route.CapacityHint != nil:
			capacities[route.ID] = RouteCapacity{Value: route.CapacityHint, Source: RouteCapacitySourceEntered}
		case reported:
			capacities[route.ID] = RouteCapacity{Value: &danger, Source: RouteCapacitySourceDangerFlag}
		case route.DirectionChangeable && established && flowP90 > 0:
			capacity := historyCapacityFactor * flowP90
			capacities[route.ID] = RouteCapacity{Value: &capacity, Source: RouteCapacitySourceHistory}
		case !route.DirectionChangeable && estimated:
			capacities[route.ID] = RouteCapacity{Value: &queued, Source: RouteCapacitySourceQueuedThroughput}
		default:
			capacities[route.ID] = RouteCapacity{Value: nil, Source: RouteCapacitySourceUnknown}
		}
	}

	return capacities
}

func queuedThroughputCapacity(samples []float64) (float64, bool) {
	if len(samples) < queuedThroughputMinSamples {
		return 0, false
	}

	sorted := slices.Sorted(slices.Values(samples))
	middle := len(sorted) / 2

	median := sorted[middle]
	if len(sorted)%2 == 0 {
		median = (sorted[middle-1] + sorted[middle]) / 2
	}

	if median <= 0 {
		return 0, false
	}

	return median, true
}

// QueuedThroughputSamples は、方向変更可でないルートのうち、停滞警戒が QueuedWatchHold 以上続いているルートについて、
// このサイクルのスナップショットの通過量（両向きの和）を返す（ADR-0178）。
// watches は Flow Control の応答の停滞警戒（警戒が立った時刻。立っていないルートは含めない）。
func QueuedThroughputSamples(routes []Route, snapshot Snapshot, watches map[string]time.Time, at time.Time) map[string]float64 {
	scores := make(map[string]RouteScore, len(snapshot.RouteScores))
	for _, score := range snapshot.RouteScores {
		if score.Exhaustive {
			scores[score.RouteID] = score
		}
	}

	samples := map[string]float64{}

	for _, route := range routes {
		if route.DirectionChangeable {
			continue
		}

		since, watched := watches[route.ID]
		if !watched || at.Sub(since) < QueuedWatchHold {
			continue
		}

		score, observed := scores[route.ID]
		if !observed {
			continue
		}

		samples[route.ID] = score.Forward + score.Backward
	}

	return samples
}
