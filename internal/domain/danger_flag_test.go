package domain

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"
)

func TestDangerFlagTogglesBetweenIncludeOnlyTogglesAfterThePreviousCycle(t *testing.T) {
	start := time.Unix(0, 0)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	lowered := at(3)

	flags := []DangerFlag{
		{Target: GraphAnchor{RouteID: "r-before"}, RaisedAt: at(0), LoweredAt: &lowered},
		{Target: GraphAnchor{RouteID: "r-edge"}, RaisedAt: at(2)},
		{Target: GraphAnchor{PointID: "p-at-end"}, RaisedAt: at(4)},
		{Target: GraphAnchor{RouteID: "r-after"}, RaisedAt: at(5)},
	}

	var got []string
	for _, toggle := range DangerFlagTogglesBetween(flags, at(2), at(4)) {
		got = append(got, toggle.Target.PointID+toggle.Target.RouteID+map[bool]string{true: " up", false: " down"}[toggle.Raised])
	}

	if want := []string{"r-before down", "p-at-end up"}; !slices.Equal(got, want) {
		t.Errorf("toggles in (2m, 4m] = %v, want %v", got, want)
	}

	raised := DangerFlagsRaisedAsOf(flags, at(3))
	if _, ok := raised[GraphAnchor{RouteID: "r-before"}]; ok || len(raised) != 1 {
		t.Errorf("raised as of the lowering = %v, want only r-edge", raised)
	}
}

func TestDangerFlagCapacityRecordsOnlyAPositiveObservedValue(t *testing.T) {
	people, nobody := 4.0, 0.0
	snapshot := Snapshot{
		RouteScores: []RouteScore{
			{RouteID: "r-busy", Forward: 3, Backward: 2, Exhaustive: true},
			{RouteID: "r-empty", Exhaustive: true},
			{RouteID: "r-partial", Forward: 3, Exhaustive: false},
		},
		PointScores: []PointScore{
			{PointID: "p-crowded", PeopleScore: &people, Exhaustive: true},
			{PointID: "p-empty", PeopleScore: &nobody, Exhaustive: true},
			{PointID: "p-unscored", Exhaustive: true},
		},
	}

	got := map[string]string{}
	for _, target := range []GraphAnchor{
		{RouteID: "r-busy"}, {RouteID: "r-empty"}, {RouteID: "r-partial"}, {RouteID: "r-unobserved"}, {PointID: "p-crowded"}, {PointID: "p-empty"}, {PointID: "p-unscored"},
	} {
		got[target.PointID+target.RouteID] = "none"
		if recorded := DangerFlagCapacity(snapshot, target); recorded != nil {
			got[target.PointID+target.RouteID] = fmt.Sprint(*recorded)
		}
	}

	want := map[string]string{"r-busy": "5", "r-empty": "none", "r-partial": "none", "r-unobserved": "none", "p-crowded": "4", "p-empty": "none", "p-unscored": "none"}
	if !maps.Equal(got, want) {
		t.Errorf("recorded capacities = %v, want %v", got, want)
	}
}
