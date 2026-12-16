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
		{ID: "r-danger"},
		{ID: "r-history"},
		{ID: "r-zero"},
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

	flowP90s := map[string]float64{"r-entered": 100, "r-danger": 100, "r-history": 15, "r-zero": 0}

	got := map[string]string{}

	for routeID, capacity := range ResolveRouteCapacities(routes, flags, flowP90s) {
		text := "none"
		if capacity.Value != nil {
			text = fmt.Sprint(*capacity.Value)
		}

		got[routeID] = text + "/" + map[RouteCapacitySource]string{
			RouteCapacitySourceUnknown: "unknown", RouteCapacitySourceEntered: "entered",
			RouteCapacitySourceDangerFlag: "danger", RouteCapacitySourceHistory: "history",
		}[capacity.Source]
	}

	want := map[string]string{
		"r-entered": "40/entered",
		"r-danger":  "8/danger",
		"r-history": "30/history",
		"r-zero":    "none/unknown",
		"r-none":    "none/unknown",
	}
	if !maps.Equal(got, want) {
		t.Errorf("capacities = %v, want %v", got, want)
	}
}
