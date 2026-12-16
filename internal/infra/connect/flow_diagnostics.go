package connect

import (
	"fmt"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
)

func decodeFlowDiagnostics(outcome *domain.OptimizationOutcome) (*flowv1.Diagnostics, error) {
	diagnostics := new(flowv1.Diagnostics)
	if outcome == nil || outcome.Diagnostics == nil {
		return diagnostics, nil
	}

	if err := storedProtoJSON.Unmarshal(outcome.Diagnostics, diagnostics); err != nil {
		return nil, fmt.Errorf("decode flow diagnostics: %w", err)
	}

	return diagnostics, nil
}

func newProtoFlowCycle(outcome domain.OptimizationOutcome) (*observationv1.FlowCycle, error) {
	diagnostics, err := decodeFlowDiagnostics(&outcome)
	if err != nil {
		return nil, err
	}

	evidences := make([]*observationv1.FlowTriggerEvidence, 0, len(diagnostics.GetTriggerEvidences()))
	for _, evidence := range diagnostics.GetTriggerEvidences() {
		converted := &observationv1.FlowTriggerEvidence{
			Source: flowEnum[observationv1.FlowTriggerEvidenceSource](
				evidence.GetSource().String(), observationv1.FlowTriggerEvidenceSource_value),
			OccurredAt:     evidence.GetOccurredAt(),
			Target:         nil,
			MetricValue:    evidence.MetricValue,
			ThresholdValue: evidence.ThresholdValue,
			DurationMin:    evidence.DurationMin,
			Queued:         queuedFlowEvidence(evidence),
		}

		switch {
		case evidence.EdgeId != nil:
			converted.Target = &observationv1.FlowTriggerEvidence_RouteId{RouteId: evidence.GetEdgeId()}
		case evidence.NodeId != nil:
			converted.Target = &observationv1.FlowTriggerEvidence_PointId{PointId: evidence.GetNodeId()}
		}

		evidences = append(evidences, converted)
	}

	fallbacks := make([]*observationv1.FlowFallback, 0, len(diagnostics.GetFallbacksApplied()))
	for _, fallback := range diagnostics.GetFallbacksApplied() {
		converted := &observationv1.FlowFallback{
			Kind:             flowEnum[observationv1.FlowFallbackKind](fallback.GetKind().String(), observationv1.FlowFallbackKind_value),
			Reason:           fallback.GetReason(),
			AffectedPointIds: nil,
			AffectedRouteIds: nil,
		}

		for _, key := range fallback.GetAffectedTargets() {
			pointID, routeID := flowTarget(key)
			switch {
			case pointID != "":
				converted.AffectedPointIds = append(converted.AffectedPointIds, pointID)
			case routeID != "":
				converted.AffectedRouteIds = append(converted.AffectedRouteIds, routeID)
			}
		}

		fallbacks = append(fallbacks, converted)
	}

	feedback := new(flowv1.FeedbackValues)
	if outcome.FeedbackValues != nil {
		if err := storedProtoJSON.Unmarshal(outcome.FeedbackValues, feedback); err != nil {
			return nil, fmt.Errorf("decode flow feedback values: %w", err)
		}
	}

	var reproductionError *float64
	if feedback.ForecastSummary != nil {
		reproductionError = proto.Float64(feedback.GetForecastSummary().GetReproductionError())
	}

	var proposals *observationv1.FlowProposals

	if outcome.Verdict == flowv1.Verdict_VERDICT_OPTIMIZED.String() && outcome.OptimizationResult != nil {
		if proposals, err = newProtoFlowProposals(outcome.OptimizationResult); err != nil {
			return nil, err
		}
	}

	return &observationv1.FlowCycle{
		Verdict:           flowEnum[observationv1.FlowVerdict](outcome.Verdict, observationv1.FlowVerdict_value),
		JudgedAt:          timestamppb.New(outcome.ServerTime),
		TriggerEvidences:  evidences,
		Fallbacks:         fallbacks,
		ReproductionError: reproductionError,
		Proposals:         proposals,
	}, nil
}

func newProtoFlowDiagnostics(
	outcome *domain.OptimizationOutcome,
) ([]*observationv1.FlowElementState, []*observationv1.FlowWarning, error) {
	diagnostics, err := decodeFlowDiagnostics(outcome)
	if err != nil {
		return nil, nil, err
	}

	states := make([]*observationv1.FlowElementState, 0, len(diagnostics.GetElementStates()))
	for _, record := range diagnostics.GetElementStates() {
		skipped := make([]observationv1.FlowJudgement, 0, len(record.GetSkipped()))
		for _, judgement := range record.GetSkipped() {
			skipped = append(skipped, flowEnum[observationv1.FlowJudgement](judgement.String(), observationv1.FlowJudgement_value))
		}

		state := &observationv1.FlowElementState{
			TargetKey: record.GetTargetKey(), //nolint:staticcheck // deprecated but still filled for clients that read it.
			Observation: flowEnum[observationv1.FlowObservationState](
				record.GetObservation().String(), observationv1.FlowObservationState_value),
			History:    flowEnum[observationv1.FlowHistoryTier](record.GetHistory().String(), observationv1.FlowHistoryTier_value),
			LinePoints: record.GetLinePoints(),
			Skipped:    skipped,
			Target:     nil,
		}

		switch pointID, routeID := flowTarget(record.GetTargetKey()); {
		case pointID != "":
			state.Target = &observationv1.FlowElementState_PointId{PointId: pointID}
		case routeID != "":
			state.Target = &observationv1.FlowElementState_RouteId{RouteId: routeID}
		default:
			continue
		}

		states = append(states, state)
	}

	warnings := make([]*observationv1.FlowWarning, 0, len(diagnostics.GetWarnings()))
	for _, warning := range diagnostics.GetWarnings() {
		context := make(map[string]string, len(warning.GetContext()))
		for _, entry := range warning.GetContext() {
			context[entry.GetKey()] = scalarText(entry.GetValue())
		}

		warnings = append(warnings, &observationv1.FlowWarning{
			Code:    flowEnum[observationv1.FlowWarningCode](warning.GetCode().String(), observationv1.FlowWarningCode_value),
			Context: context,
		})
	}

	return states, warnings, nil
}

func flowTarget(key string) (pointID, routeID string) {
	if id, ok := strings.CutPrefix(key, "node:"); ok {
		return id, ""
	}

	return "", strings.TrimPrefix(key, "edge:")
}

func queuedFlowEvidence(evidence *flowv1.TriggerEvidence) bool {
	if evidence.Queued != nil {
		return evidence.GetQueued()
	}

	switch evidence.GetSource() {
	case flowv1.TriggerEvidenceSource_TRIGGER_EVIDENCE_SOURCE_SURGE,
		flowv1.TriggerEvidenceSource_TRIGGER_EVIDENCE_SOURCE_HIGH_STAGNATION,
		flowv1.TriggerEvidenceSource_TRIGGER_EVIDENCE_SOURCE_PUNCTURE:
		return evidence.MetricValue == nil
	case flowv1.TriggerEvidenceSource_TRIGGER_EVIDENCE_SOURCE_UNSPECIFIED,
		flowv1.TriggerEvidenceSource_TRIGGER_EVIDENCE_SOURCE_DANGER,
		flowv1.TriggerEvidenceSource_TRIGGER_EVIDENCE_SOURCE_QUEUE_DIVERSITY,
		flowv1.TriggerEvidenceSource_TRIGGER_EVIDENCE_SOURCE_QUEUE_EXPIRED,
		flowv1.TriggerEvidenceSource_TRIGGER_EVIDENCE_SOURCE_ONE_WAY_REVIEW:
		return false
	}

	return false
}

func flowEnum[T ~int32](name string, values map[string]int32) T {
	return T(values["FLOW_"+name])
}

func scalarText(value *flowv1.ScalarValue) string {
	switch kind := value.GetKind().(type) {
	case *flowv1.ScalarValue_StringValue:
		return kind.StringValue
	case *flowv1.ScalarValue_DoubleValue:
		return strconv.FormatFloat(kind.DoubleValue, 'g', -1, 64)
	case *flowv1.ScalarValue_IntValue:
		return strconv.FormatInt(kind.IntValue, 10)
	case *flowv1.ScalarValue_BoolValue:
		return strconv.FormatBool(kind.BoolValue)
	default:
		return ""
	}
}
