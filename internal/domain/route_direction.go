package domain

import "errors"

var (
	ErrRouteRequired          = errors.New("route ID is required")
	ErrRouteDirectionRequired = errors.New("route direction is required")
	ErrRouteNotFound          = errors.New("route not found")
	ErrRouteAuthoredOneWay    = errors.New("route is authored one-way")
)

type RouteDirection int

const (
	RouteDirectionUnspecified RouteDirection = iota
	RouteDirectionBothWays
	RouteDirectionFromTo
	RouteDirectionToFrom
)
