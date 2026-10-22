package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Results are append-only events; the action row is only a latest-result cache.
// Neither a stop result nor its acknowledgment commits or abandons the attempt.
func (s *Store) FinishRecoveryStop(ctx context.Context, intent seam.RecoveryStopIntent, observation seam.RecoveryObservation, reply seam.RecoveryStopReply) (seam.RecoveryStopReply, error) {
	if reply.Outcome == "terminal_observed" || reply.Outcome == "stopped" {
		if !observation.Qualified || observation.CompletedAt == nil || *observation.CompletedAt <= 0 || observation.ThreadID != intent.Session.ProviderSessionID || observation.TurnID != intent.Session.ProviderTurnID || observation.TipTurnID != observation.TurnID || (observation.State != "completed" && observation.State != "interrupted" && observation.State != "failed") {
			return reply, errors.New("stop result requires explicit exact-turn terminal metadata")
		}
		if reply.Outcome == "stopped" && (!reply.TerminalNotification || !reply.InterruptRequested || observation.State != "interrupted") {
			return reply, errors.New("stopped result requires correlated interruption evidence")
		}
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRow(ctx, `SELECT intent_json FROM provider_recovery_stops WHERE command_id=?`, string(intent.Request.CommandID)).Scan(&raw); err != nil {
		return reply, err
	}
	var saved seam.RecoveryStopIntent
	if err := json.Unmarshal([]byte(raw), &saved); err != nil {
		return reply, err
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
	if err := appendStopEvent(ctx, tx, intent, reply.RecoveryEventID, "stop_result", string(evidence), body); err != nil {
		return reply, err
	}
	if _, err := tx.Exec(ctx, `UPDATE provider_recovery_stops SET result_json=? WHERE command_id=?`, string(body), string(intent.Request.CommandID)); err != nil {
		return reply, err
	}
	if err := tx.Commit(); err != nil {
		return reply, err
	}
	s.log.Info("conversation: retained stop recorded", "module", "conversation", "operation_id", intent.OperationID, "source_operation_id", intent.Request.AttemptOperationID, "command_id", intent.Request.CommandID, "recovery_event_id", reply.RecoveryEventID, "outcome", reply.Outcome, "remote_state", observation.State, "interrupt_requested", reply.InterruptRequested, "interrupt_acknowledged", reply.InterruptAcknowledged, "terminal_notification", reply.TerminalNotification)
	return reply, nil
}
