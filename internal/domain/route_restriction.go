package domain

import "time"

type RouteRestriction struct {
	RouteID         string
	Closed          bool
	OperatedBy      string
	OperatedAt      time.Time
	DeliveredClosed bool
}

func UndeliveredRouteRestrictions(restrictions []RouteRestriction) []RouteRestriction {
	var undelivered []RouteRestriction

	for _, restriction := range restrictions {
		if restriction.Closed != restriction.DeliveredClosed {
			undelivered = append(undelivered, restriction)
		}
	}

	return undelivered
}

func ClosedRoutes(restrictions []RouteRestriction) map[string]bool {
	closed := map[string]bool{}

	for _, restriction := range restrictions {
		if restriction.Closed {
			closed[restriction.RouteID] = true
		}
	}

	return closed
}
