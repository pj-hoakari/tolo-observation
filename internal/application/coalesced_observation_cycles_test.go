package application_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/application"
)

const coalesceInterval = 30 * time.Second

type reportKey struct{}

type cycleRun struct {
	eventID string
	report  int
	start   time.Duration
	end     time.Duration
}

type cycleRecorder struct {
	start    time.Time
	duration func(eventID string) time.Duration
	fail     func(report int) bool
	panics   func(report int) bool

	mu   sync.Mutex
	runs []cycleRun
}

func (r *cycleRecorder) Run(ctx context.Context, _, eventID string, _ time.Time) error {
	begun := time.Since(r.start)
	time.Sleep(r.duration(eventID))

	report, _ := ctx.Value(reportKey{}).(int)

	r.mu.Lock()
	r.runs = append(r.runs, cycleRun{eventID: eventID, report: report, start: begun, end: time.Since(r.start)})
	r.mu.Unlock()

	if r.panics(report) {
		panic("cycle panicked")
	}

	if r.fail(report) {
		return errors.New("downstream rejected the context token")
	}

	return nil
}

func (r *cycleRecorder) recorded() []cycleRun {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.runs)
}

func newCycleRecorder(duration func(eventID string) time.Duration) *cycleRecorder {
	return &cycleRecorder{start: time.Now(), duration: duration, fail: func(int) bool { return false }, panics: func(int) bool { return false }}
}

func lasting(d time.Duration) func(string) time.Duration {
	return func(string) time.Duration { return d }
}

func reportAt(t *testing.T, cycles *application.CoalescedObservationCycles, start time.Time, at time.Duration, eventID string, report int) {
	t.Helper()

	time.Sleep(time.Until(start.Add(at)))

	if err := cycles.Run(context.WithValue(context.Background(), reportKey{}, report), testTenantPublicID, eventID, time.Now()); err != nil {
		t.Errorf("Run(report %d) error = %v", report, err)
	}
}

func TestCoalescedObservationCyclesRunTheFirstReportAndOneTrailingCyclePerInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := newCycleRecorder(lasting(0))
		cycles := application.NewCoalescedObservationCycles(recorder, coalesceInterval)

		for report, at := range []time.Duration{0, 5 * time.Second, 10 * time.Second, 15 * time.Second, 20 * time.Second} {
			reportAt(t, cycles, recorder.start, at, testEventPublicID, report)
		}

		reportAt(t, cycles, recorder.start, 70*time.Second, testEventPublicID, 5)
		time.Sleep(time.Minute)

		want := []cycleRun{
			{eventID: testEventPublicID, report: 0, start: 0, end: 0},
			{eventID: testEventPublicID, report: 4, start: 30 * time.Second, end: 30 * time.Second},
			{eventID: testEventPublicID, report: 5, start: 70 * time.Second, end: 70 * time.Second},
		}
		if got := recorder.recorded(); !slices.Equal(got, want) {
			t.Errorf("cycles = %+v, want %+v", got, want)
		}
	})
}

func TestCoalescedObservationCyclesOutliveTheirCancelledReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		finished := make(chan error, 1)
		cycles := application.NewCoalescedObservationCycles(cycleFunc(
			func(ctx context.Context, _, _ string, _ time.Time) error {
				time.Sleep(10 * time.Second)

				finished <- ctx.Err()

				return nil
			},
		), coalesceInterval)

		ctx, cancel := context.WithCancel(context.Background())
		if err := cycles.Run(ctx, testTenantPublicID, testEventPublicID, start); err != nil {
			t.Errorf("Run() error = %v", err)
		}

		if waited := time.Since(start); waited != 0 {
			t.Errorf("Run() returned after %s, want it not to wait for the first cycle", waited)
		}

		cancel()

		if err := <-finished; err != nil {
			t.Errorf("cycle context error = %v, want the cycle to survive its report's cancellation", err)
		}
	})
}

func TestCoalescedObservationCyclesOfOneEventNeverOverlap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := newCycleRecorder(lasting(45 * time.Second))
		cycles := application.NewCoalescedObservationCycles(recorder, coalesceInterval)

		reportAt(t, cycles, recorder.start, 0, testEventPublicID, 0)

		reportAt(t, cycles, recorder.start, 10*time.Second, testEventPublicID, 1)
		reportAt(t, cycles, recorder.start, 35*time.Second, testEventPublicID, 2)

		if returned := time.Since(recorder.start); returned != 35*time.Second {
			t.Errorf("a report during a running cycle returned at %s, want 35s without waiting for a cycle", returned)
		}

		time.Sleep(3 * time.Minute)

		want := []cycleRun{
			{eventID: testEventPublicID, report: 0, start: 0, end: 45 * time.Second},
			{eventID: testEventPublicID, report: 2, start: 45 * time.Second, end: 90 * time.Second},
		}
		if got := recorder.recorded(); !slices.Equal(got, want) {
			t.Errorf("cycles = %+v, want %+v", got, want)
		}
	})
}

func TestCoalescedObservationCyclesDoNotDelayOtherEvents(t *testing.T) {
	const otherEventID = "0123456789abcdef"

	synctest.Test(t, func(t *testing.T) {
		recorder := newCycleRecorder(func(eventID string) time.Duration {
			if eventID == testEventPublicID {
				return 45 * time.Second
			}

			return 0
		})
		cycles := application.NewCoalescedObservationCycles(recorder, coalesceInterval)

		reportAt(t, cycles, recorder.start, 0, testEventPublicID, 0)

		synctest.Wait()
		reportAt(t, cycles, recorder.start, 0, otherEventID, 1)
		synctest.Wait()

		want := []cycleRun{{eventID: otherEventID, report: 1, start: 0, end: 0}}
		if got := recorder.recorded(); !slices.Equal(got, want) {
			t.Errorf("cycles finished while the other event's cycle runs = %+v, want %+v", got, want)
		}

		time.Sleep(time.Minute)
	})
}

func TestCoalescedObservationCyclesRecoverFromAFailedTrailingCycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := newCycleRecorder(lasting(0))
		recorder.fail = func(report int) bool { return report == 1 }
		cycles := application.NewCoalescedObservationCycles(recorder, coalesceInterval)

		reportAt(t, cycles, recorder.start, 0, testEventPublicID, 0)
		reportAt(t, cycles, recorder.start, 10*time.Second, testEventPublicID, 1)
		reportAt(t, cycles, recorder.start, 70*time.Second, testEventPublicID, 2)
		synctest.Wait()

		want := []cycleRun{
			{eventID: testEventPublicID, report: 0, start: 0, end: 0},
			{eventID: testEventPublicID, report: 1, start: 30 * time.Second, end: 30 * time.Second},
			{eventID: testEventPublicID, report: 2, start: 70 * time.Second, end: 70 * time.Second},
		}
		if got := recorder.recorded(); !slices.Equal(got, want) {
			t.Errorf("cycles = %+v, want %+v", got, want)
		}
	})
}

func TestCoalescedObservationCyclesSurviveAPanickingTrailingCycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recorder := newCycleRecorder(lasting(0))
		recorder.panics = func(report int) bool { return report == 1 }
		cycles := application.NewCoalescedObservationCycles(recorder, coalesceInterval)

		reportAt(t, cycles, recorder.start, 0, testEventPublicID, 0)
		reportAt(t, cycles, recorder.start, 10*time.Second, testEventPublicID, 1)
		reportAt(t, cycles, recorder.start, 70*time.Second, testEventPublicID, 2)
		synctest.Wait()

		want := []cycleRun{
			{eventID: testEventPublicID, report: 0, start: 0, end: 0},
			{eventID: testEventPublicID, report: 1, start: 30 * time.Second, end: 30 * time.Second},
			{eventID: testEventPublicID, report: 2, start: 70 * time.Second, end: 70 * time.Second},
		}
		if got := recorder.recorded(); !slices.Equal(got, want) {
			t.Errorf("cycles = %+v, want %+v", got, want)
		}
	})
}

func TestCoalescedObservationCyclesPassOnWhenTheirReportWasReceived(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()

		var received []time.Duration

		cycles := application.NewCoalescedObservationCycles(cycleFunc(
			func(_ context.Context, _, _ string, receivedAt time.Time) error {
				received = append(received, receivedAt.Sub(start))

				return nil
			},
		), coalesceInterval)

		for range 3 {
			receivedAt := time.Now()

			time.Sleep(time.Second)

			if err := cycles.Run(context.Background(), testTenantPublicID, testEventPublicID, receivedAt); err != nil {
				t.Errorf("Run() error = %v", err)
			}
		}

		time.Sleep(time.Minute)
		synctest.Wait()

		if want := []time.Duration{0, 2 * time.Second}; !slices.Equal(received, want) {
			t.Errorf("cycles got reports received at %v, want %v: the first report, then the newest coalesced one", received, want)
		}
	})
}
