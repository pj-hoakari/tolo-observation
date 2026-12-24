package application

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

type CoalescedObservationCycles struct {
	cycle    ObservationCycleRunner
	interval time.Duration
	mu       sync.Mutex
	events   map[string]*eventCycles
}

type eventCycles struct {
	started time.Time
	busy    bool
	pending func()
}

func NewCoalescedObservationCycles(cycle ObservationCycleRunner, interval time.Duration) *CoalescedObservationCycles {
	return &CoalescedObservationCycles{
		cycle:    cycle,
		interval: interval,
		mu:       sync.Mutex{},
		events:   map[string]*eventCycles{},
	}
}

func (c *CoalescedObservationCycles) Run(ctx context.Context, tenantPublicID, eventID string, receivedAt time.Time) error {
	c.mu.Lock()

	event, ok := c.events[eventID]
	if !ok {
		event = &eventCycles{started: time.Time{}, busy: false, pending: nil}
		c.events[eventID] = event
	}

	if !event.busy && time.Since(event.started) >= c.interval {
		event.busy = true
		event.started = time.Now()
		c.mu.Unlock()

		defer c.finish(event)

		return c.cycle.Run(ctx, tenantPublicID, eventID, receivedAt)
	}

	detached := context.WithoutCancel(ctx)
	event.pending = func() {
		if err := c.cycle.Run(detached, tenantPublicID, eventID, receivedAt); err != nil {
			slog.WarnContext(detached, "observation cycle failed", "event_id", eventID, "error", err)
		}
	}

	c.schedulePending(event)
	c.mu.Unlock()

	return nil
}

func (c *CoalescedObservationCycles) finish(event *eventCycles) {
	c.mu.Lock()
	defer c.mu.Unlock()

	event.busy = false
	c.schedulePending(event)
}

func (c *CoalescedObservationCycles) schedulePending(event *eventCycles) {
	if event.busy || event.pending == nil {
		return
	}

	event.busy = true

	time.AfterFunc(time.Until(event.started.Add(c.interval)), func() {
		c.mu.Lock()
		run := event.pending
		event.pending = nil
		event.started = time.Now()
		c.mu.Unlock()

		defer func() {
			if r := recover(); r != nil {
				slog.Error("observation cycle panicked", "panic", r)
			}
		}()
		defer c.finish(event)

		run()
	})
}
