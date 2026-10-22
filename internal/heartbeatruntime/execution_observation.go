package heartbeatruntime

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const heartbeatHostScope = "this_host"

func executionObservation(state, reason string, now time.Time) *seam.HeartbeatExecutionObservation {
	return &seam.HeartbeatExecutionObservation{State: state, Scope: heartbeatHostScope, ObservedAt: now, Reason: reason}
}

func terminalExecution(outcome seam.Outcome) (string, bool) {
	switch outcome {
	case seam.OutcomeCompleted:
		return "completed", true
	case seam.OutcomeFailed:
		return "failed", true
	case seam.OutcomeCancelled:
		return "cancelled", true
	case seam.OutcomeHeld:
		return "held", true
	case seam.OutcomeUncertain:
		return "uncertain", true
	default:
		return "", false
	}
}

func sameHeartbeatIdentity(a, b seam.ConversationCoordinate) bool {
	return a.StandingAgentID == b.StandingAgentID && a.ConversationID == b.ConversationID
}

func exactActivity(snapshot seam.AgentActivitySnapshot, accepted seam.Accepted, target seam.ConversationCoordinate) (seam.ActiveWorkItem, bool) {
	operationID := accepted.OperationID
	if operationID == "" || accepted.StandingAgentID != target.StandingAgentID || accepted.ConversationID != target.ConversationID || snapshot.StandingAgentID != target.StandingAgentID || snapshot.ConversationID != target.ConversationID {
		return seam.ActiveWorkItem{}, false
	}
	for _, item := range snapshot.Operations {
		if item.OperationID == operationID && item.StandingAgentID == target.StandingAgentID && item.ConversationID == target.ConversationID {
			return item, true
		}
	}
	return seam.ActiveWorkItem{}, false
}

func (s *Service) unknownExecution(occurrence seam.HeartbeatOccurrence, now time.Time, reason string, accepted *seam.Accepted) *seam.HeartbeatExecutionObservation {
	out := executionObservation("unknown", reason, now)
	if accepted != nil {
		out.OperationID = accepted.OperationID
	}
	if s.Logger != nil {
		s.Logger.Debug("heartbeat.execution_observation", "module", "heartbeat", "occurrence_id", occurrence.OccurrenceID, "wake_origin_id", occurrence.WakeOriginID, "operation_id", out.OperationID, "reason", reason, "state", out.State)
	}
	return out
}

func (s *Service) observeOccurrenceExecution(ctx context.Context, occurrence seam.HeartbeatOccurrence) *seam.HeartbeatExecutionObservation {
	now := time.Now().UTC()
	if occurrence.WakeOriginID == "" {
		if occurrence.State == seam.HeartbeatOccurrenceHeld {
			return executionObservation("held", "occurrence_held", now)
		}
		return nil
	}
	producer, err := s.occurrenceProducer(s.Lifetime, occurrence)
	if err != nil {
		return s.unknownExecution(occurrence, now, "producer_unavailable", nil)
	}
	var activity seam.AgentActivitySnapshot
	activityErr := errors.New("heartbeat: activity unavailable")
	if s.Activity != nil {
		activity, activityErr = s.Activity.ReadActiveWork(ctx, occurrence.Destination.StandingAgentID, occurrence.Destination.ConversationID)
	}
	view, executionErr := s.Conversations.ReadInboxWake(ctx, producer, occurrence.WakeOriginID)
	if executionErr != nil {
		return s.unknownExecution(occurrence, now, "execution_read_failed", nil)
	}
	if err := validateHeartbeatInboxItem(occurrence, view); err != nil {
		return s.unknownExecution(occurrence, now, "inbox_identity_mismatch", view.Accepted)
	}
	accepted := view.Accepted
	if result := view.Result; result != nil {
		if state, ok := terminalExecution(result.Outcome); ok {
			out := executionObservation(state, "receipt_observed", now)
			out.OperationID, out.ReceiptID = result.OperationID, result.ReceiptID
			return out
		}
		return s.unknownExecution(occurrence, now, "invalid_result_outcome", accepted)
	}
	if accepted != nil {
		if accepted.State != seam.AcceptanceAccepted {
			return s.unknownExecution(occurrence, now, "inbox_acceptance_not_accepted", accepted)
		}
		if activityErr != nil || !activity.Available || activity.Closing {
			return s.unknownExecution(occurrence, now, "activity_unavailable", accepted)
		}
		item, found := exactActivity(activity, *accepted, occurrence.Destination)
		if !found {
			if activity.Truncated {
				return s.unknownExecution(occurrence, now, "activity_truncated", accepted)
			}
			return s.unknownExecution(occurrence, now, "activity_missing", accepted)
		}
		switch item.State {
		case seam.ActiveWorkQueued, seam.ActiveWorkRunning, seam.ActiveWorkOperatorWait, seam.ActiveWorkCancelling:
			out := executionObservation(string(item.State), "activity_observed", now)
			out.OperationID = accepted.OperationID
			return out
		default:
			return s.unknownExecution(occurrence, now, "activity_state_invalid", accepted)
		}
	}
	// These are delivery observations, not operation outcomes. Keep the
	// occurrence unresolved until the operator explicitly releases it.
	if view.Item.OperationID == "" && view.Item.State == "removed" {
		return executionObservation("removed", "inbox_removed", now)
	}
	if view.Item.OperationID == "" && view.Item.State == "failed" {
		cause := view.Item.Cause
		if cause == "" {
			cause = "inbox_delivery_failed"
		}
		return executionObservation("delivery_failed", cause, now)
	}
	if stop, stopErr := s.Conversations.ReadWakeStop(ctx, producer, occurrence.WakeOriginID); stopErr == nil && stop != nil {
		out := executionObservation("stopped", "wake_stop_observed", now)
		out.OperationID, out.ReceiptID = stop.OperationID, stop.ReceiptID
		return out
	} else if stopErr != nil {
		return s.unknownExecution(occurrence, now, "wake_stop_read_failed", nil)
	}
	if view.Item.State == "pending" {
		return executionObservation("enrolled", "awaiting_inbox_batch", now)
	}
	return s.unknownExecution(occurrence, now, "inbox_not_accepted", nil)
}
