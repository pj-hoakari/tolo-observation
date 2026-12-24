package connect

import (
	"context"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

const (
	lastDownstreamStartMetric = "time_to_last_downstream_start_seconds"
	endToEndMetric            = "cycle_end_to_end_duration_seconds"
	pastStartDeadlineMetric   = "cycles_aborted_past_start_deadline"
)

func (f observationFlow) cycleSamples(t *testing.T) map[string]metricdata.HistogramDataPoint[float64] {
	t.Helper()

	var collected metricdata.ResourceMetrics

	if err := f.metrics.Collect(context.Background(), &collected); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}

	samples := map[string]metricdata.HistogramDataPoint[float64]{}

	for _, scope := range collected.ScopeMetrics {
		for _, recorded := range scope.Metrics {
			if recorded.Name == pastStartDeadlineMetric {
				continue
			}

			histogram, ok := recorded.Data.(metricdata.Histogram[float64])
			if !ok || len(histogram.DataPoints) != 1 {
				t.Fatalf("%s = %+v, want a histogram with one data point", recorded.Name, recorded.Data)
			}

			samples[recorded.Name] = histogram.DataPoints[0]
		}
	}

	return samples
}

func TestDeliveredObservationCycleRecordsItsDurations(t *testing.T) {
	flow := newObservationFlow(t)
	flow.flow.respondWith(operationTestResult(), operationTestFeedback())
	flow.operation.hang("RequestProposalDelivery")

	_, elapsed := reportForOperation(t, flow, "0c1e3e7100000001")

	samples := flow.cycleSamples(t)

	for _, name := range []string{lastDownstreamStartMetric, endToEndMetric} {
		sample, ok := samples[name]
		if !ok || sample.Count != 1 {
			t.Fatalf("%s has %d samples, want 1", name, sample.Count)
		}

		if sample.Sum <= 0 || sample.Sum > elapsed.Seconds() {
			t.Errorf("%s = %gs, want it within the %s the report took", name, sample.Sum, elapsed)
		}

		if !slices.Contains(sample.Bounds, 30) || !slices.Contains(sample.Bounds, 120) {
			t.Errorf("%s bucket bounds = %v, want 30 s and 120 s among them", name, sample.Bounds)
		}
	}

	delay := samples[endToEndMetric].Sum - samples[lastDownstreamStartMetric].Sum
	if want := (operationTestTimeout / 2).Seconds(); delay < want {
		t.Errorf("end-to-end exceeds the last downstream start by %gs, want at least %gs for the hanging Operation call", delay, want)
	}
}

func TestSkippedObservationCycleCountsOptimizeAsItsLastDownstreamStart(t *testing.T) {
	const optimizeDuration = 500 * time.Millisecond

	flow := newObservationFlow(t)
	flow.flow.respondWith(nil, nil)

	gate := make(chan chan struct{}, 1)
	flow.flow.holdCalls(gate)

	go func() {
		release := <-gate

		time.Sleep(optimizeDuration)
		close(release)
	}()

	reportForOperation(t, flow, "0c1e3e7100000003")

	samples := flow.cycleSamples(t)

	delay := samples[endToEndMetric].Sum - samples[lastDownstreamStartMetric].Sum
	if want := (optimizeDuration / 2).Seconds(); delay < want {
		t.Errorf("end-to-end exceeds the last downstream start by %gs, want at least %gs for the Optimize call", delay, want)
	}
}

func TestFailedObservationCycleRecordsNoDurations(t *testing.T) {
	flow := newObservationFlow(t)
	flow.flow.setUnavailable(true)

	reportForOperation(t, flow, "0c1e3e7100000002")

	if samples := flow.cycleSamples(t); len(samples) != 0 {
		t.Errorf("recorded %v, want nothing for a cycle whose Optimize failed", samples)
	}
}
