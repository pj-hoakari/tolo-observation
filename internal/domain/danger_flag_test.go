package domain

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"
)

func TestPendingDangerFlagTogglesAreTheUnsentTogglesUpToTheCycle(t *testing.T) {
	start := time.Unix(0, 0)
	at := func(minutes int) *time.Time {
		moment := start.Add(time.Duration(minutes) * time.Minute)

		return &moment
	}

	flags := []DangerFlag{
		{Target: GraphAnchor{RouteID: "r-delivered"}, RaisedAt: *at(0), UpSentAt: at(1), LoweredAt: at(2), DownSentAt: at(3)},
		{Target: GraphAnchor{RouteID: "r-lowered"}, RaisedAt: *at(0), UpSentAt: at(1), LoweredAt: at(3)},
		{Target: GraphAnchor{RouteID: "r-both"}, RaisedAt: *at(1), LoweredAt: at(2)},
		{Target: GraphAnchor{PointID: "p-late"}, RaisedAt: *at(0)},
		{Target: GraphAnchor{RouteID: "r-after"}, RaisedAt: *at(5)},
	}

	var got []string
	for _, toggle := range PendingDangerFlagToggles(flags, *at(4)) {
		got = append(got, toggle.Target.PointID+toggle.Target.RouteID+map[bool]string{true: " up", false: " down"}[toggle.Raised])
	}

	if want := []string{"r-lowered down", "r-both up", "r-both down", "p-late up"}; !slices.Equal(got, want) {
		t.Errorf("pending toggles until 4m = %v, want %v", got, want)
	}

	raised := DangerFlagsRaisedAsOf(flags, *at(4))
	if _, ok := raised[GraphAnchor{PointID: "p-late"}]; !ok || len(raised) != 1 {
		t.Errorf("raised as of 4m = %v, want only p-late", raised)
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
