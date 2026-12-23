package heartbeatruntime

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const heartbeatHostScope = "this_host"

func executionObservation(state, reason string, now time.Time) *seam.HeartbeatExecutionObservation {
	return &seam.HeartbeatExecutionObservation{State: seam.HeartbeatExecutionState(state), Scope: heartbeatHostScope, ObservedAt: now, Reason: reason}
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
	case seam.OutcomeInterrupted:
		return "interrupted", true
	default:
		return "", false
	}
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

// boundedRaw carries a provider/wire value outside the closed set verbatim,
// bounded to 64 bytes, so the reason names what was actually observed.
func boundedRaw(value string) string {
	if len(value) > 64 {
		return value[:64]
	}
	return value
}

// unobservedExecution reports why the execution could not be observed: the
// source was absent ("unavailable"), only partly visible ("partial"), or the
// read or its value failed ("observation_failed"). The reason names the cause.
func (s *Service) unobservedExecution(occurrence seam.HeartbeatOccurrence, state string, now time.Time, reason string, accepted *seam.Accepted) *seam.HeartbeatExecutionObservation {
	out := executionObservation(state, reason, now)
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
	if s.Store.RestoredOccurrence(occurrence.PrincipalID, occurrence.OccurrenceID) {
		// Reconstructed from the schedule's saved record at load: its wake
		// handle, if any, belonged to the previous process. Its own saved
		// resolution is the record. Nothing is re-read and nothing is assumed.
		return restoredExecution(occurrence, now)
	}
	if occurrence.WakeOriginID == "" {
		if occurrence.State == seam.HeartbeatOccurrenceHeld {
			return executionObservation("held", "occurrence_held", now)
		}
		return nil
	}
	producer, err := s.occurrenceProducer(s.Lifetime, occurrence)
	if err != nil {
		return s.unobservedExecution(occurrence, "unavailable", now, "producer_unavailable", nil)
	}
	var activity seam.AgentActivitySnapshot
	activityErr := errors.New("heartbeat: activity unavailable")
	if s.Activity != nil {
		activity, activityErr = s.Activity.ReadActiveWork(ctx, occurrence.Destination.StandingAgentID, occurrence.Destination.ConversationID)
	}
	view, executionErr := s.Conversations.ReadInboxWake(ctx, producer, occurrence.WakeOriginID)
	if executionErr != nil {
		return s.unobservedExecution(occurrence, "observation_failed", now, "execution_read_failed", nil)
	}
	accepted := view.Accepted
	if result := view.Result; result != nil {
		if state, ok := terminalExecution(result.Outcome); ok {
			out := executionObservation(state, "receipt_observed", now)
			out.OperationID, out.ReceiptID = result.OperationID, result.ReceiptID
			return out
		}
		return s.unobservedExecution(occurrence, "observation_failed", now, "result_outcome_"+boundedRaw(string(result.Outcome)), accepted)
	}
	if accepted != nil {
		if accepted.State != seam.AcceptanceAccepted {
			return s.unobservedExecution(occurrence, "unavailable", now, "inbox_acceptance_"+boundedRaw(string(accepted.State)), accepted)
		}
		if activityErr != nil || !activity.Available || activity.Closing {
			return s.unobservedExecution(occurrence, "unavailable", now, "activity_unavailable", accepted)
		}
		item, found := exactActivity(activity, *accepted, occurrence.Destination)
		if !found {
			if activity.Truncated {
				return s.unobservedExecution(occurrence, "partial", now, "activity_truncated", accepted)
			}
			return s.unobservedExecution(occurrence, "unavailable", now, "activity_missing", accepted)
		}
		switch item.State {
		case seam.ActiveWorkQueued, seam.ActiveWorkRunning, seam.ActiveWorkOperatorWait, seam.ActiveWorkCancelling:
			out := executionObservation(string(item.State), "activity_observed", now)
			out.OperationID = accepted.OperationID
			return out
		default:
			return s.unobservedExecution(occurrence, "observation_failed", now, "activity_state_"+boundedRaw(string(item.State)), accepted)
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
		return s.unobservedExecution(occurrence, "observation_failed", now, "wake_stop_read_failed", nil)
	}
	if view.Item.State == "pending" {
		return executionObservation("enrolled", "awaiting_inbox_batch", now)
	}
	return s.unobservedExecution(occurrence, "unavailable", now, "inbox_item_"+boundedRaw(string(view.Item.State)), nil)
}
