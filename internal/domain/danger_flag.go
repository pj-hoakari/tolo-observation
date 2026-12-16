package domain

import (
	"errors"
	"time"
)

var (
	ErrDangerFlagTargetRequired = errors.New("danger flag target is required")
	ErrPointNotFound            = errors.New("point not found")
)

type DangerFlag struct {
	ID               int64
	Target           GraphAnchor
	RecordedCapacity *float64
	RaisedBy         string
	RaisedAt         time.Time
	LoweredAt        *time.Time
	UpSentAt         *time.Time
	DownSentAt       *time.Time
}

func (f DangerFlag) RaisedAsOf(at time.Time) bool {
	return !f.RaisedAt.After(at) && (f.LoweredAt == nil || f.LoweredAt.After(at))
}

func DangerFlagsRaisedAsOf(flags []DangerFlag, at time.Time) map[GraphAnchor]DangerFlag {
	raised := map[GraphAnchor]DangerFlag{}

	for _, flag := range flags {
		if flag.RaisedAsOf(at) {
			raised[flag.Target] = flag
		}
	}

	return raised
}

type DangerFlagToggle struct {
	FlagID     int64
	Target     GraphAnchor
	Raised     bool
	OperatedAt time.Time
}

func PendingDangerFlagToggles(flags []DangerFlag, until time.Time) []DangerFlagToggle {
	var toggles []DangerFlagToggle

	for _, flag := range flags {
		if flag.UpSentAt == nil && !flag.RaisedAt.After(until) {
			toggles = append(toggles, DangerFlagToggle{FlagID: flag.ID, Target: flag.Target, Raised: true, OperatedAt: flag.RaisedAt})
		}

		if flag.DownSentAt == nil && flag.LoweredAt != nil && !flag.LoweredAt.After(until) {
			toggles = append(toggles, DangerFlagToggle{FlagID: flag.ID, Target: flag.Target, Raised: false, OperatedAt: *flag.LoweredAt})
		}
	}

	return toggles
}

func DangerFlagCapacity(snapshot Snapshot, target GraphAnchor) *float64 {
	if target.RouteID != "" {
		for _, score := range snapshot.RouteScores {
			if flow := score.Forward + score.Backward; score.RouteID == target.RouteID && score.Exhaustive && flow > 0 {
				return &flow
			}
		}

		return nil
	}

	for _, score := range snapshot.PointScores {
		if score.PointID == target.PointID && score.Exhaustive && score.PeopleScore != nil && *score.PeopleScore > 0 {
			return score.PeopleScore
		}
	}

	return nil
}
