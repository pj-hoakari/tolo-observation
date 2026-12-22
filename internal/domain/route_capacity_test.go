package domain

import (
	"fmt"
	"maps"
	"testing"
	"time"
)

func TestResolveRouteCapacitiesTakesTheFirstAvailableSource(t *testing.T) {
	value := func(v float64) *float64 { return &v }
	raised := func(routeID string, recorded *float64) DangerFlag {
		return DangerFlag{Target: GraphAnchor{RouteID: routeID}, RecordedCapacity: recorded, RaisedAt: time.Unix(0, 0)}
	}

	routes := []Route{
		{ID: "r-entered", CapacityHint: value(40)},
		{ID: "r-entered-changeable", DirectionChangeable: true, CapacityHint: value(50)},
		{ID: "r-danger"},
		{ID: "r-history", DirectionChangeable: true},
		{ID: "r-history-not-changeable"},
		{ID: "r-queued"},
		{ID: "r-queued-changeable", DirectionChangeable: true},
		{ID: "r-queued-few"},
		{ID: "r-zero", DirectionChangeable: true},
		{ID: "r-none"},
	}

	flags := []DangerFlag{
		raised("r-entered", value(5)),
		raised("r-danger", value(12)),
		raised("r-danger", value(8)),
		raised("r-danger", nil),
		raised("r-zero", value(0)),
		{Target: GraphAnchor{PointID: "r-none"}, RecordedCapacity: value(3)},
	}

	flowP90s := map[string]float64{
		"r-entered": 100, "r-danger": 100, "r-history": 15, "r-history-not-changeable": 15, "r-zero": 0,
	}

	queued := map[string][]float64{
		"r-danger":            {1, 1, 1},
		"r-queued":            {14, 10, 12, 30},
		"r-queued-changeable": {12, 12, 12},
		"r-queued-few":        {12, 12},
	}

	names := map[RouteCapacitySource]string{
		RouteCapacitySourceUnknown: "unknown", RouteCapacitySourceEntered: "entered",
		RouteCapacitySourceDangerFlag: "danger", RouteCapacitySourceHistory: "history",
		RouteCapacitySourceQueuedThroughput: "queued",
	}

	got := map[string]string{}

	for routeID, capacity := range ResolveRouteCapacities(routes, flags, flowP90s, queued) {
		text := "none"
		if capacity.Value != nil {
			text = fmt.Sprint(*capacity.Value)
		}

		got[routeID] = text + "/" + names[capacity.Source]
	}

	want := map[string]string{
		"r-entered":                "40/entered",
		"r-entered-changeable":     "50/entered",
		"r-danger":                 "8/danger",
		"r-history":                "30/history",
		"r-history-not-changeable": "none/unknown",
		"r-queued":                 "13/queued",
		"r-queued-changeable":      "none/unknown",
		"r-queued-few":             "none/unknown",
		"r-zero":                   "none/unknown",
		"r-none":                   "none/unknown",
	}
	if !maps.Equal(got, want) {
		t.Errorf("capacities = %v, want %v", got, want)
	}
}

func TestQueuedThroughputSamplesNeedAStagnationWatchHeldForTwoMinutes(t *testing.T) {
	at := time.Date(2027, 1, 25, 10, 0, 0, 0, time.UTC)

	routes := []Route{
		{ID: "elevator"},
		{ID: "stairs", DirectionChangeable: true},
		{ID: "fresh"},
		{ID: "calm"},
		{ID: "unobserved"},
		{ID: "partial"},
	}

	snapshot := Snapshot{RouteScores: []RouteScore{
		{RouteID: "elevator", Forward: 11, Backward: 1, Exhaustive: true},
		{RouteID: "stairs", Forward: 20, Backward: 0, Exhaustive: true},
		{RouteID: "fresh", Forward: 6, Backward: 0, Exhaustive: true},
		{RouteID: "calm", Forward: 6, Backward: 0, Exhaustive: true},
		{RouteID: "partial", Forward: 6, Backward: 0, Exhaustive: false},
	}}

	watches := map[string]time.Time{
		"elevator":   at.Add(-QueuedWatchHold),
		"stairs":     at.Add(-10 * time.Minute),
		"fresh":      at.Add(-time.Minute),
		"unobserved": at.Add(-10 * time.Minute),
		"partial":    at.Add(-10 * time.Minute),
	}

	got := QueuedThroughputSamples(routes, snapshot, watches, at)

	if want := map[string]float64{"elevator": 12}; !maps.Equal(got, want) {
		t.Errorf("QueuedThroughputSamples() = %v, want %v", got, want)
	}
}
