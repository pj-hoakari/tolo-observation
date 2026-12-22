package connect

import (
	"fmt"
	"slices"

	"google.golang.org/protobuf/types/known/timestamppb"

	kernelv1 "github.com/pj-hoakari/tolo-kernel-proto/gen/tolo/kernel/v1"
	flowv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/flow/v1"
	observationv1 "github.com/pj-hoakari/tolo-observation/gen/tolo/observation/v1"
	"github.com/pj-hoakari/tolo-observation/internal/application"
	"github.com/pj-hoakari/tolo-observation/internal/domain"
)

var (
	proposedRouteDirections = map[flowv1.ProposedDirection]observationv1.RouteDirection{
		flowv1.ProposedDirection_PROPOSED_DIRECTION_A_TO_B:        observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO,
		flowv1.ProposedDirection_PROPOSED_DIRECTION_B_TO_A:        observationv1.RouteDirection_ROUTE_DIRECTION_TO_FROM,
		flowv1.ProposedDirection_PROPOSED_DIRECTION_BIDIRECTIONAL: observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS,
	}
	flowDirectionChanges = map[flowv1.DirectionChangeType]observationv1.FlowDirectionChange{
		flowv1.DirectionChangeType_DIRECTION_CHANGE_TYPE_CONVERT_ONEWAY: observationv1.FlowDirectionChange_FLOW_DIRECTION_CHANGE_CONVERT_ONE_WAY,
		flowv1.DirectionChangeType_DIRECTION_CHANGE_TYPE_RELEASE_ONEWAY: observationv1.FlowDirectionChange_FLOW_DIRECTION_CHANGE_RELEASE_ONE_WAY,
		flowv1.DirectionChangeType_DIRECTION_CHANGE_TYPE_FLIP_ONEWAY:    observationv1.FlowDirectionChange_FLOW_DIRECTION_CHANGE_FLIP_ONE_WAY,
	}
	flowRestrictionReasons = map[flowv1.RestrictionReason]observationv1.FlowRestrictionReason{
		flowv1.RestrictionReason_RESTRICTION_REASON_UNDRAINABLE_STAGNATION: observationv1.FlowRestrictionReason_FLOW_RESTRICTION_REASON_UNDRAINABLE_STAGNATION,
		flowv1.RestrictionReason_RESTRICTION_REASON_RESIDUAL_TAU:           observationv1.FlowRestrictionReason_FLOW_RESTRICTION_REASON_RESIDUAL_STAGNATION,
		flowv1.RestrictionReason_RESTRICTION_REASON_PUNCTURE:               observationv1.FlowRestrictionReason_FLOW_RESTRICTION_REASON_PUNCTURE,
		flowv1.RestrictionReason_RESTRICTION_REASON_NODE_DANGER_UPSTREAM:   observationv1.FlowRestrictionReason_FLOW_RESTRICTION_REASON_DANGER_UPSTREAM,
		flowv1.RestrictionReason_RESTRICTION_REASON_OVERLOAD:               observationv1.FlowRestrictionReason_FLOW_RESTRICTION_REASON_OVERLOAD,
	}
	routeCapacitySources = map[domain.RouteCapacitySource]observationv1.RouteCapacitySource{
		domain.RouteCapacitySourceEntered:          observationv1.RouteCapacitySource_ROUTE_CAPACITY_SOURCE_ENTERED,
		domain.RouteCapacitySourceDangerFlag:       observationv1.RouteCapacitySource_ROUTE_CAPACITY_SOURCE_DANGER_FLAG,
		domain.RouteCapacitySourceHistory:          observationv1.RouteCapacitySource_ROUTE_CAPACITY_SOURCE_HISTORY,
		domain.RouteCapacitySourceQueuedThroughput: observationv1.RouteCapacitySource_ROUTE_CAPACITY_SOURCE_QUEUED_THROUGHPUT,
	}
	protoRouteDirections = map[domain.RouteDirection]observationv1.RouteDirection{
		domain.RouteDirectionBothWays: observationv1.RouteDirection_ROUTE_DIRECTION_BOTH_WAYS,
		domain.RouteDirectionFromTo:   observationv1.RouteDirection_ROUTE_DIRECTION_FROM_TO,
		domain.RouteDirectionToFrom:   observationv1.RouteDirection_ROUTE_DIRECTION_TO_FROM,
	}
)

func newProtoFlowProposals(stored []byte) (*observationv1.FlowProposals, error) {
	result := new(flowv1.OptimizationResult)
	if err := storedProtoJSON.Unmarshal(stored, result); err != nil {
		return nil, fmt.Errorf("decode flow optimization result: %w", err)
	}

	proposals := &observationv1.FlowProposals{
		DirectionProposals:   nil,
		RestrictionProposals: nil,
		DetourProposals:      nil,
	}

	for _, proposal := range result.GetDirectionProposal() {
		change, ok := flowDirectionChanges[proposal.GetChangeType()]
		if !ok {
			continue
		}

		proposals.DirectionProposals = append(proposals.DirectionProposals, &observationv1.FlowDirectionProposal{
			RouteId:           proposal.GetEdgeId(),
			ProposedDirection: proposedRouteDirections[proposal.GetProposedDirection()],
			Change:            change,
			Confidence:        proposal.GetConfidence(),
		})
	}

	for _, proposal := range result.GetRestrictionProposal() {
		if !actionableRestriction(proposal) {
			continue
		}

		proposals.RestrictionProposals = append(proposals.RestrictionProposals, &observationv1.FlowRestrictionProposal{
			RouteId: proposal.GetEdgeId(),
			Action: flowEnum[observationv1.FlowRestrictionAction](
				proposal.GetAction().String(), observationv1.FlowRestrictionAction_value),
			LimitValue: proposal.LimitValue,
			Reason:     flowRestrictionReasons[proposal.GetReason()],
			Confidence: proposal.GetConfidence(),
			LimitRatio: proposal.LimitRatio,
		})
	}

	for _, detour := range result.GetDetourPaths() {
		proposals.DetourProposals = append(proposals.DetourProposals, &observationv1.FlowDetourProposal{
			OriginRouteId: detour.GetOriginEdgeId(),
			RouteIds:      detour.GetEdgeIds(),
			Confidence:    detour.GetConfidence(),
		})
	}

	return proposals, nil
}

func actionableRestriction(proposal *flowv1.RestrictionProposal) bool {
	switch proposal.GetAction() {
	case flowv1.RestrictionAction_RESTRICTION_ACTION_CLOSE:
		return true
	case flowv1.RestrictionAction_RESTRICTION_ACTION_LIMIT:
		return proposal.LimitRatio != nil && proposal.GetLimitRatio() < 1
	case flowv1.RestrictionAction_RESTRICTION_ACTION_RESUME, flowv1.RestrictionAction_RESTRICTION_ACTION_UNSPECIFIED:
		return false
	default:
		return false
	}
}

func dropProposalsOutsideGraph(proposals *observationv1.FlowProposals, controls []application.RouteControl) {
	if proposals == nil {
		return
	}

	inGraph := make(map[string]bool, len(controls))
	closed := make(map[string]bool, len(controls))

	for _, control := range controls {
		inGraph[control.Route.ID] = true
		closed[control.Route.ID] = control.Restriction != nil && control.Restriction.Closed
	}

	proposals.DirectionProposals = slices.DeleteFunc(proposals.DirectionProposals, func(proposal *observationv1.FlowDirectionProposal) bool {
		return !inGraph[proposal.GetRouteId()]
	})
	proposals.RestrictionProposals = slices.DeleteFunc(proposals.RestrictionProposals, func(proposal *observationv1.FlowRestrictionProposal) bool {
		return !inGraph[proposal.GetRouteId()] ||
			(closed[proposal.GetRouteId()] && proposal.GetAction() == observationv1.FlowRestrictionAction_FLOW_RESTRICTION_ACTION_CLOSE)
	})
	proposals.DetourProposals = slices.DeleteFunc(proposals.DetourProposals, func(proposal *observationv1.FlowDetourProposal) bool {
		return !inGraph[proposal.GetOriginRouteId()] || slices.ContainsFunc(proposal.GetRouteIds(), func(routeID string) bool { return !inGraph[routeID] })
	})
}

func newProtoRouteControls(controls []application.RouteControl) []*observationv1.RouteControlState {
	converted := make([]*observationv1.RouteControlState, 0, len(controls))

	for _, control := range controls {
		attribute := kernelv1.DirectionAttribute_DIRECTION_ATTRIBUTE_BOTH_WAYS
		if control.Route.OneWay {
			attribute = kernelv1.DirectionAttribute_DIRECTION_ATTRIBUTE_ONE_WAY
		}

		state := &observationv1.RouteControlState{
			RouteId:             control.Route.ID,
			DirectionAttribute:  attribute,
			DirectionChangeable: control.Route.DirectionChangeable,
			CurrentDirection:    protoRouteDirections[control.Direction],
			Capacity:            nil,
			Restriction:         nil,
		}

		if control.Capacity.Value != nil {
			state.Capacity = &observationv1.RouteCapacity{
				Value:  *control.Capacity.Value,
				Source: routeCapacitySources[control.Capacity.Source],
			}
		}

		if restriction := control.Restriction; restriction != nil {
			state.Restriction = &observationv1.RouteRestriction{
				Closed:     restriction.Closed,
				OperatedBy: restriction.OperatedBy,
				OperatedAt: timestamppb.New(restriction.OperatedAt),
			}
		}

		converted = append(converted, state)
	}

	return converted
}
