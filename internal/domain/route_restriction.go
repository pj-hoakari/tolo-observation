package domain

import "time"

type RouteRestriction struct {
	RouteID         string
	Closed          bool
	OperatedBy      string
	OperatedAt      time.Time
	DeliveredClosed bool
}
