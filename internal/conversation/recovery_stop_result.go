package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Results are append-only events; the stop record is only a latest-result
// cache. Neither a stop result nor its acknowledgment commits or abandons the attempt.
func (s *Store) FinishRecoveryStop(_ context.Context, intent seam.RecoveryStopIntent, observation seam.RecoveryObservation, reply seam.RecoveryStopReply) (seam.RecoveryStopReply, error) {
	if reply.Outcome == "terminal_observed" || reply.Outcome == "stopped" {
		if !observation.Qualified || observation.CompletedAt == nil || *observation.CompletedAt <= 0 || observation.ThreadID != intent.Session.ProviderSessionID || observation.TurnID != intent.Session.ProviderTurnID || observation.TipTurnID != observation.TurnID || (observation.State != "completed" && observation.State != "interrupted" && observation.State != "failed") {
			return reply, errors.New("stop result requires explicit exact-turn terminal metadata")
		}
		if reply.Outcome == "stopped" && (!reply.TerminalNotification || !reply.InterruptRequested || observation.State != "interrupted") {
			return reply, errors.New("stopped result requires correlated interruption evidence")
		}
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	saved := f.stops[intent.Request.CommandID]
	if saved == nil {
		return reply, conversationMissing("recovery_stop_missing")
	}
	if saved.Request != intent.Request || saved.OperationID != intent.OperationID {
		return reply, errors.New("stop action identity changed")
	}
	reply.RecoveryEventID = seam.NewOpaqueID()
	evidence, err := json.Marshal(observation)
	if err != nil {
		return reply, err
	}
	body, err := json.Marshal(reply)
	if err != nil {
		return reply, err
	}
	s.appendStopEventLocked(f, intent, reply.RecoveryEventID, "stop_result", string(evidence), body)
	cached := reply
	saved.Reply = &cached
	s.log.Info("conversation: retained stop recorded", "module", "conversation", "operation_id", intent.OperationID, "source_operation_id", intent.Request.AttemptOperationID, "command_id", intent.Request.CommandID, "recovery_event_id", reply.RecoveryEventID, "outcome", reply.Outcome, "remote_state", observation.State, "interrupt_requested", reply.InterruptRequested, "interrupt_acknowledged", reply.InterruptAcknowledged, "terminal_notification", reply.TerminalNotification)
	return reply, nil
}
