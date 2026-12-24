package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/repository"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

var ErrStartDeadlinePassed = errors.New("internal JWT expired before the next downstream call")

const historyWindow = 30 * time.Minute

type GraphSupply interface {
	CurrentGraph(ctx context.Context, eventID string) (domain.Graph, error)
	ObservationPointMappings(ctx context.Context, eventID, revisionID string) ([]domain.ObservationPointMapping, error)
	QrLocations(ctx context.Context, tenantPublicID, eventID, revisionID string) ([]domain.ObservationPointMapping, error)
}

type OptimizeInput struct {
	TenantPublicID              string
	EventType                   domain.EventType
	Graph                       domain.Graph
	RouteDirections             map[string]domain.RouteDirection
	DangerFlags                 map[domain.GraphAnchor]domain.DangerFlag
	DangerToggles               []domain.DangerFlagToggle
	RouteCapacities             map[string]domain.RouteCapacity
	ClosedRoutes                map[string]bool
	RouteRestrictionChanges     []domain.RouteRestriction
	Snapshot                    domain.Snapshot
	Gaps                        domain.Gaps
	SensorSetChanges            []domain.SensorSet
	History                     []domain.Snapshot
	ArcHistory                  []domain.ArcHistory
	AvailableHistory            time.Duration
	Previous                    *domain.OptimizationOutcome
	ServerTime                  time.Time
	RestrictionProposalsEnabled bool
}

type FlowControl interface {
	Optimize(ctx context.Context, input OptimizeInput) (domain.OptimizationOutcome, error)
}

type Operation interface {
	RequestProposalDelivery(ctx context.Context, tenantPublicID, eventID string, outcome domain.OptimizationOutcome) error
	RecordFeedbackValues(ctx context.Context, tenantPublicID, eventID string, outcome domain.OptimizationOutcome) error
}

type GuestStatusPublisher interface {
	PublishGuestStatus(ctx context.Context, status domain.GuestStatus) error
}

type ObservationCycleRunner interface {
	Run(ctx context.Context, tenantPublicID, eventID string, receivedAt time.Time) error
}

type ObservationCycleConfig struct {
	Window           time.Duration
	OptimizeTimeout  time.Duration
	OperationTimeout time.Duration
	Now              func() time.Time
	Metrics          *CycleMetrics
}

type ObservationCycle struct {
	graphs       GraphSupply
	flow         FlowControl
	operation    Operation
	devices      repository.EdgeDeviceRepository
	holds        *HeartbeatLossHolds
	measurements repository.MeasurementRepository
	snapshots    repository.SnapshotRepository
	settings     repository.ObservationSettingsRepository
	directions   repository.RouteDirectionRepository
	dangerFlags  repository.DangerFlagRepository
	baselines    repository.RouteFlowBaselineRepository
	restrictions repository.RouteRestrictionRepository
	guests       repository.GuestStatusRepository
	guestPublish GuestStatusPublisher
	config       ObservationCycleConfig
}

func NewObservationCycle(
	graphs GraphSupply,
	flow FlowControl,
	operation Operation,
	devices repository.EdgeDeviceRepository,
	holds *HeartbeatLossHolds,
	measurements repository.MeasurementRepository,
	snapshots repository.SnapshotRepository,
	settings repository.ObservationSettingsRepository,
	directions repository.RouteDirectionRepository,
	dangerFlags repository.DangerFlagRepository,
	baselines repository.RouteFlowBaselineRepository,
	restrictions repository.RouteRestrictionRepository,
	guests repository.GuestStatusRepository,
	guestPublish GuestStatusPublisher,
	config ObservationCycleConfig,
) *ObservationCycle {
	if config.Now == nil {
		config.Now = time.Now
	}

	return &ObservationCycle{
		graphs:       graphs,
		flow:         flow,
		operation:    operation,
		devices:      devices,
		holds:        holds,
		measurements: measurements,
		snapshots:    snapshots,
		settings:     settings,
		directions:   directions,
		dangerFlags:  dangerFlags,
		baselines:    baselines,
		restrictions: restrictions,
		guests:       guests,
		guestPublish: guestPublish,
		config:       config,
	}
}

func (c *ObservationCycle) Run(ctx context.Context, tenantPublicID, eventID string, receivedAt time.Time) error {
	err := c.run(ctx, tenantPublicID, eventID, receivedAt)
	if errors.Is(err, ErrStartDeadlinePassed) {
		c.config.Metrics.pastStartDeadline.Add(ctx, 1)
	}

	return err
}

func (c *ObservationCycle) run(ctx context.Context, tenantPublicID, eventID string, receivedAt time.Time) error {
	if err := ensureStartDeadline(ctx); err != nil {
		return err
	}

	graph, err := c.graphs.CurrentGraph(ctx, eventID)
	if err != nil {
		return fmt.Errorf("get current graph: %w", err)
	}

	if err := ensureStartDeadline(ctx); err != nil {
		return err
	}

	mappings, err := c.graphs.ObservationPointMappings(ctx, eventID, graph.RevisionID)
	if err != nil {
		return fmt.Errorf("get observation point mappings: %w", err)
	}

	if err := ensureStartDeadline(ctx); err != nil {
		return err
	}

	qrLocations, err := c.graphs.QrLocations(ctx, tenantPublicID, eventID, graph.RevisionID)
	if err != nil {
		return fmt.Errorf("get qr locations: %w", err)
	}

	mappings = append(mappings, qrLocations...)

	windowEnd := c.config.Now().Truncate(time.Microsecond)
	windowStart := windowEnd.Add(-c.config.Window)

	measurements, err := c.measurements.ListWindowEndingSince(ctx, eventID, windowEnd.Add(-domain.MaxHold))
	if err != nil {
		return fmt.Errorf("list window measurements: %w", err)
	}

	states, err := c.observationPointStates(ctx, eventID, windowEnd)
	if err != nil {
		return err
	}

	snapshot, gaps, composed, err := domain.NewSnapshot(eventID, windowStart, windowEnd, measurements, mappings, states)
	if err != nil {
		return err
	}

	recorded, err := c.snapshots.ListSensorSets(ctx, eventID)
	if err != nil {
		return fmt.Errorf("list sensor sets: %w", err)
	}

	sensorSets, updated := domain.TrackSensorSets(recorded, composed, windowEnd)

	if err := c.snapshots.SaveSensorSets(ctx, eventID, updated); err != nil {
		return fmt.Errorf("save sensor sets: %w", err)
	}

	settings, err := findObservationSettings(ctx, c.settings, eventID)
	if err != nil {
		return err
	}

	directions, err := c.directions.ListByEvent(ctx, eventID)
	if err != nil {
		return fmt.Errorf("list route directions: %w", err)
	}

	history, err := c.snapshots.ListSnapshotsEndingAfter(ctx, eventID, windowEnd.Add(-historyWindow))
	if err != nil {
		return fmt.Errorf("list history snapshots: %w", err)
	}

	history = domain.HistorySinceSensorSetChanges(history, sensorSets)

	since := windowEnd.Add(-time.Duration(settings.HistoryWindowDays) * 24 * time.Hour)

	arcHistory, err := c.snapshots.SummarizeArcHistory(ctx, eventID, since)
	if err != nil {
		return fmt.Errorf("summarize arc history: %w", err)
	}

	availableHistory, err := c.availableHistory(ctx, eventID, windowEnd)
	if err != nil {
		return err
	}

	if err := c.snapshots.SaveSnapshot(ctx, tenantPublicID, snapshot); err != nil {
		return fmt.Errorf("save snapshot: %w", err)
	}

	if err := c.publishGuestStatus(ctx, tenantPublicID, eventID, windowEnd); err != nil {
		return err
	}

	var (
		latestSaved   *domain.OptimizationOutcome
		previousCycle time.Time
	)

	latest, err := c.snapshots.LatestOptimizationOutcome(ctx, eventID)

	switch {
	case err == nil:
		latestSaved = &latest
		previousCycle = latest.ServerTime
	case !errors.Is(err, repository.ErrOptimizationOutcomeMissing):
		return fmt.Errorf("find previous optimization outcome: %w", err)
	}

	previous := latestSaved

	if latestSaved != nil {
		lastOptimized := latestSaved

		if latestSaved.Verdict != domain.VerdictOptimized {
			found, err := c.snapshots.LatestOptimizedOutcome(ctx, eventID)

			switch {
			case err == nil:
				lastOptimized = &found
			case errors.Is(err, repository.ErrOptimizationOutcomeMissing):
				lastOptimized = nil
			default:
				return fmt.Errorf("find last optimized outcome: %w", err)
			}
		}

		withLastResult := *latestSaved
		withLastResult.OptimizationResult = nil

		if lastOptimized != nil &&
			lastOptimized.GraphRevisionID == graph.RevisionID &&
			len(domain.SensorSetsChangedAfter(sensorSets, lastOptimized.ServerTime)) == 0 {
			withLastResult.OptimizationResult = lastOptimized.OptimizationResult
		}

		previous = &withLastResult
	}

	sensorSetChanges := domain.SensorSetsChangedAfter(sensorSets, previousCycle)

	if err := c.discardRouteCapacities(ctx, tenantPublicID, eventID, sensorSetChanges); err != nil {
		return err
	}

	flowP90s, err := c.freezeFlowP90s(ctx, tenantPublicID, eventID, arcHistory)
	if err != nil {
		return err
	}

	queuedThroughputs, err := c.baselines.ListQueuedThroughputs(ctx, eventID)
	if err != nil {
		return fmt.Errorf("list route queued throughputs: %w", err)
	}

	dangerFlags, err := c.dangerFlags.ListByEvent(ctx, eventID)
	if err != nil {
		return fmt.Errorf("list danger flags: %w", err)
	}

	dangerToggles := domain.PendingDangerFlagToggles(dangerFlags, windowEnd)

	restrictions, err := c.restrictions.ListByEvent(ctx, eventID)
	if err != nil {
		return fmt.Errorf("list route restrictions: %w", err)
	}

	restrictionChanges := domain.UndeliveredRouteRestrictions(restrictions)

	if err := ensureStartDeadline(ctx); err != nil {
		return err
	}

	optimizeCtx, cancel := context.WithTimeout(ctx, c.config.OptimizeTimeout)
	defer cancel()

	lastDownstreamStart := time.Now()

	outcome, err := c.flow.Optimize(optimizeCtx, OptimizeInput{
		TenantPublicID:              tenantPublicID,
		EventType:                   settings.EventType,
		Graph:                       graph,
		RouteDirections:             directions,
		DangerFlags:                 domain.DangerFlagsRaisedAsOf(dangerFlags, windowEnd),
		DangerToggles:               dangerToggles,
		RouteCapacities:             domain.ResolveRouteCapacities(graph.Routes, dangerFlags, flowP90s, queuedThroughputs),
		ClosedRoutes:                domain.ClosedRoutes(restrictions),
		RouteRestrictionChanges:     restrictionChanges,
		Snapshot:                    snapshot,
		Gaps:                        gaps,
		SensorSetChanges:            sensorSetChanges,
		History:                     history,
		ArcHistory:                  arcHistory,
		AvailableHistory:            availableHistory,
		Previous:                    previous,
		ServerTime:                  windowEnd,
		RestrictionProposalsEnabled: settings.RestrictionProposalsEnabled,
	})
	if err != nil {
		return fmt.Errorf("optimize: %w", err)
	}

	outcome.SnapshotID = snapshot.ID

	if err := c.snapshots.SaveOptimizationOutcome(ctx, eventID, latestSaved, outcome); err != nil {
		return fmt.Errorf("save optimization outcome: %w", err)
	}

	queuedSamples := domain.QueuedThroughputSamples(graph.Routes, snapshot, outcome.StagnationWatches, windowEnd)
	if err := c.baselines.AddQueuedThroughputs(ctx, tenantPublicID, eventID, windowEnd, queuedSamples); err != nil {
		return fmt.Errorf("add route queued throughputs: %w", err)
	}

	var deadlineErr error

	if outcome.OptimizationResult != nil || outcome.FeedbackValues != nil {
		deadlineErr = ensureStartDeadline(ctx)
		if deadlineErr == nil {
			lastDownstreamStart = time.Now()

			c.deliverToOperation(ctx, tenantPublicID, eventID, outcome)
		}
	}

	if deadlineErr == nil {
		downstreamEnd := time.Now()
		c.config.Metrics.record(ctx, lastDownstreamStart.Sub(receivedAt), downstreamEnd.Sub(receivedAt))
	}

	if err := c.dangerFlags.MarkTogglesSent(ctx, tenantPublicID, eventID, dangerToggles, windowEnd); err != nil {
		return fmt.Errorf("mark danger flag toggles sent: %w", err)
	}

	if err := c.restrictions.MarkDelivered(ctx, tenantPublicID, eventID, restrictionChanges); err != nil {
		return fmt.Errorf("mark route restrictions delivered: %w", err)
	}

	return deadlineErr
}

func ensureStartDeadline(ctx context.Context) error {
	expiresAt, ok := tenantctx.ExpiresAtFromContext(ctx)
	if ok && !time.Now().Before(expiresAt) {
		return ErrStartDeadlinePassed
	}

	return nil
}

func (c *ObservationCycle) publishGuestStatus(ctx context.Context, tenantPublicID, eventID string, takenAt time.Time) error {
	status, err := c.guests.SaveGuestStatus(ctx, tenantPublicID, domain.GuestStatus{
		EventID:  eventID,
		Sequence: 0,
		TakenAt:  takenAt,
		Crowd:    nil,
		Queues:   nil,
	})
	if err != nil {
		return fmt.Errorf("save guest status: %w", err)
	}

	if err := c.guestPublish.PublishGuestStatus(ctx, status); err != nil {
		slog.WarnContext(ctx, "guest status publish failed", "event_id", eventID, "sequence", status.Sequence, "error", err)
	}

	return nil
}

func (c *ObservationCycle) deliverToOperation(
	ctx context.Context,
	tenantPublicID, eventID string,
	outcome domain.OptimizationOutcome,
) {
	calls := map[string]func(context.Context, string, string, domain.OptimizationOutcome) error{
		"RequestProposalDelivery": c.operation.RequestProposalDelivery,
		"RecordFeedbackValues":    c.operation.RecordFeedbackValues,
	}

	var wg sync.WaitGroup

	for procedure, call := range calls {
		wg.Go(func() {
			callCtx, cancel := context.WithTimeout(ctx, c.config.OperationTimeout)
			defer cancel()

			if err := call(callCtx, tenantPublicID, eventID, outcome); err != nil {
				slog.WarnContext(ctx, "operation call failed", "procedure", procedure, "event_id", eventID, "error", err)
			}
		})
	}

	wg.Wait()
}

func (c *ObservationCycle) discardRouteCapacities(
	ctx context.Context,
	tenantPublicID, eventID string,
	changes []domain.SensorSet,
) error {
	for _, change := range changes {
		if change.Anchor.RouteID == "" {
			continue
		}

		if err := c.dangerFlags.DiscardRouteRecordings(ctx, tenantPublicID, eventID, change.Anchor.RouteID, change.ChangedAt); err != nil {
			return fmt.Errorf("discard danger flag recordings: %w", err)
		}

		if err := c.baselines.Discard(ctx, tenantPublicID, eventID, change.Anchor.RouteID); err != nil {
			return fmt.Errorf("discard route flow p90 and queued throughputs: %w", err)
		}
	}

	return nil
}

func (c *ObservationCycle) freezeFlowP90s(
	ctx context.Context,
	tenantPublicID, eventID string,
	arcHistory []domain.ArcHistory,
) (map[string]float64, error) {
	established := map[string]float64{}

	for _, arc := range arcHistory {
		if flowP90, ok := arc.EstablishedFlowP90(); ok {
			established[arc.RouteID] = flowP90
		}
	}

	if err := c.baselines.FreezeFlowP90s(ctx, tenantPublicID, eventID, established); err != nil {
		return nil, fmt.Errorf("freeze route flow p90: %w", err)
	}

	flowP90s, err := c.baselines.ListFlowP90s(ctx, eventID)
	if err != nil {
		return nil, fmt.Errorf("list route flow p90: %w", err)
	}

	return flowP90s, nil
}

func (c *ObservationCycle) availableHistory(ctx context.Context, eventID string, now time.Time) (time.Duration, error) {
	earliest, err := c.snapshots.EarliestSnapshotStart(ctx, eventID)
	if errors.Is(err, repository.ErrSnapshotNotFound) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("find earliest snapshot start: %w", err)
	}

	return now.Sub(earliest), nil
}

func (c *ObservationCycle) observationPointStates(
	ctx context.Context,
	eventID string,
	now time.Time,
) (map[domain.ObservationPointID]domain.ObservationPointState, error) {
	devices, err := c.devices.ListByEvent(ctx, eventID, true)
	if err != nil {
		return nil, fmt.Errorf("list edge devices: %w", err)
	}

	hold, err := c.holds.Evaluate(ctx, now)
	if err != nil {
		return nil, err
	}

	return domain.ObservationPointStates(devices, now, hold), nil
}
