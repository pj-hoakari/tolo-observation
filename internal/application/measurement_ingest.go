package application

//go:generate go tool mockgen -source=../repository/measurement.go -destination=mock_measurement_repository_test.go -package=application_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/pj-hoakari/tolo-observation/internal/domain"
	"github.com/pj-hoakari/tolo-observation/internal/repository"
	"github.com/pj-hoakari/tolo-observation/internal/tenantctx"
)

var ErrEdgeDeviceRequired = errors.New("edge_device_id is required for edge measurements")

type MeasurementInput struct {
	ObservationPointID string
	WindowStart        time.Time
	WindowEnd          time.Time
	CountIn            int32
	CountOut           int32
	MeanDetectedPeople *float64
}

type ReportMeasurementsInput struct {
	TenantID     string
	EventID      string
	EdgeDeviceID string
	Method       domain.MeasurementMethod
	Measurements []MeasurementInput
	ReceivedAt   time.Time
}

type MeasurementIngestUseCases interface {
	ReportMeasurements(ctx context.Context, input ReportMeasurementsInput) (int32, error)
}

type MeasurementIngestService struct {
	devices      repository.EdgeDeviceRepository
	measurements repository.MeasurementRepository
	graphs       GraphSupply
	cycle        ObservationCycleRunner
}

func NewMeasurementIngestService(
	devices repository.EdgeDeviceRepository,
	measurements repository.MeasurementRepository,
	graphs GraphSupply,
	cycle ObservationCycleRunner,
) *MeasurementIngestService {
	return &MeasurementIngestService{devices: devices, measurements: measurements, graphs: graphs, cycle: cycle}
}

func (s *MeasurementIngestService) ReportMeasurements(
	ctx context.Context,
	input ReportMeasurementsInput,
) (int32, error) {
	if err := tenantctx.EnsureEvent(ctx, input.EventID); err != nil {
		return 0, err
	}

	measurements := make([]domain.Measurement, 0, len(input.Measurements))

	for _, reported := range input.Measurements {
		measurement, err := domain.NewMeasurement(
			reported.ObservationPointID,
			reported.WindowStart,
			reported.WindowEnd,
			reported.CountIn,
			reported.CountOut,
			reported.MeanDetectedPeople,
		)
		if err != nil {
			return 0, err
		}

		measurements = append(measurements, measurement)
	}

	tenantPublicID, edgeDeviceID, err := s.resolveTenant(ctx, input, measurements)
	if err != nil {
		return 0, err
	}

	accepted, err := s.measurements.RecordAll(ctx, tenantPublicID, input.EventID, edgeDeviceID, measurements)
	if err != nil {
		return 0, fmt.Errorf("record measurements: %w", err)
	}

	if accepted == 0 {
		return 0, nil
	}

	if err := s.cycle.Run(ctx, tenantPublicID, input.EventID, input.ReceivedAt); err != nil {
		slog.WarnContext(ctx, "observation cycle failed", "event_id", input.EventID, "error", err)
	}

	return accepted, nil
}

func (s *MeasurementIngestService) resolveTenant(
	ctx context.Context,
	input ReportMeasurementsInput,
	measurements []domain.Measurement,
) (string, domain.EdgeDeviceID, error) {
	tenantID := strings.TrimSpace(input.TenantID)
	if tenantID != "" {
		if err := tenantctx.VerifyOwnership(ctx, tenantID); err != nil {
			return "", "", err
		}
	}

	if input.Method == domain.MeasurementMethodQR {
		tenantPublicID, err := s.resolveQRTenant(ctx, tenantID, input.EventID, measurements)

		return tenantPublicID, "", err
	}

	edgeDeviceID := strings.TrimSpace(input.EdgeDeviceID)
	if edgeDeviceID == "" {
		return "", "", ErrEdgeDeviceRequired
	}

	id, err := domain.ParseEdgeDeviceID(edgeDeviceID)
	if err != nil {
		return "", "", err
	}

	device, err := s.devices.FindByID(ctx, id)
	if err != nil {
		return "", "", fmt.Errorf("find edge device: %w", err)
	}

	if device.EventID != input.EventID {
		return "", "", ErrForeignEvent
	}

	if device.Kind == domain.EdgeDeviceKindCamera {
		return "", "", domain.ErrEdgeDeviceCameraUnsupported
	}

	if device.Unregistered {
		return "", "", domain.ErrEdgeDeviceUnregistered
	}

	for _, measurement := range measurements {
		if !device.HasObservationPoint(measurement.ObservationPointID) {
			return "", "", ErrForeignEvent
		}
	}

	return device.TenantPublicID, device.ID, nil
}

func (s *MeasurementIngestService) resolveQRTenant(
	ctx context.Context,
	tenantID, eventID string,
	measurements []domain.Measurement,
) (string, error) {
	if tenantID == "" {
		return "", domain.ErrTenantRequired
	}

	graph, err := s.graphs.CurrentGraph(ctx, eventID)
	if err != nil {
		return "", fmt.Errorf("get current graph: %w", err)
	}

	locations, err := s.graphs.QrLocations(ctx, tenantID, eventID, graph.RevisionID)
	if err != nil {
		return "", fmt.Errorf("get qr locations: %w", err)
	}

	placed := map[domain.ObservationPointID]bool{}
	for _, location := range locations {
		placed[location.ObservationPointID] = true
	}

	for _, measurement := range measurements {
		if !placed[measurement.ObservationPointID] {
			return "", ErrForeignEvent
		}
	}

	return tenantID, nil
}
