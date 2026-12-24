package application

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/metric"
)

type CycleMetrics struct {
	timeToLastDownstreamStart metric.Float64Histogram
	endToEndDuration          metric.Float64Histogram
	pastStartDeadline         metric.Int64Counter
}

func NewCycleMetrics(provider metric.MeterProvider) (*CycleMetrics, error) {
	meter := provider.Meter("github.com/pj-hoakari/tolo-observation/internal/application")
	buckets := metric.WithExplicitBucketBoundaries(0.1, 0.25, 0.5, 1, 2.5, 5, 10, 15, 20, 30, 45, 60, 90, 120, 180)

	timeToLastDownstreamStart, err := meter.Float64Histogram(
		"time_to_last_downstream_start_seconds",
		metric.WithUnit("s"),
		metric.WithDescription("Time from receiving the measurement report to starting the last downstream calls of its observation cycle."),
		buckets,
	)
	if err != nil {
		return nil, fmt.Errorf("create time_to_last_downstream_start_seconds: %w", err)
	}

	endToEndDuration, err := meter.Float64Histogram(
		"cycle_end_to_end_duration_seconds",
		metric.WithUnit("s"),
		metric.WithDescription("Time from receiving the measurement report to completing the downstream calls of its observation cycle."),
		buckets,
	)
	if err != nil {
		return nil, fmt.Errorf("create cycle_end_to_end_duration_seconds: %w", err)
	}

	pastStartDeadline, err := meter.Int64Counter(
		"cycles_aborted_past_start_deadline",
		metric.WithUnit("{cycle}"),
		metric.WithDescription("Observation cycles aborted because the internal JWT expired before their next downstream call could start."),
	)
	if err != nil {
		return nil, fmt.Errorf("create cycles_aborted_past_start_deadline: %w", err)
	}

	return &CycleMetrics{
		timeToLastDownstreamStart: timeToLastDownstreamStart,
		endToEndDuration:          endToEndDuration,
		pastStartDeadline:         pastStartDeadline,
	}, nil
}

func (m *CycleMetrics) record(ctx context.Context, timeToLastDownstreamStart, endToEndDuration time.Duration) {
	m.timeToLastDownstreamStart.Record(ctx, timeToLastDownstreamStart.Seconds())
	m.endToEndDuration.Record(ctx, endToEndDuration.Seconds())
}
