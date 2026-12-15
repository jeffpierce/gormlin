package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateWorkContinuationScope checks the live facts a successor command
// carries: it is a successor, its origin is not stopped, the named rollover is
// committed and belongs to the named predecessor, and its destination is that
// rollover's real successor.
func validateWorkContinuationScope(ctx context.Context, cmd seam.WorkDispatchCommand) error {
	if cmd.Sequence < 2 || cmd.PreviousOperationID == "" || cmd.RolloverCommandID == "" {
		return admissionProtocol("work_continuation_shape", "The successor invocation is missing its rollover coordinates.")
	}
	if err := requireNoWorkOperatorStop(ctx, cmd.WorkOriginID); err != nil {
		return err
	}
	rollover, err := readContextRollover(ctx, cmd.RolloverCommandID)
	if err != nil {
		return err
	}
	if string(rollover.SourceOperationID) != string(cmd.PreviousOperationID) {
		slog.Info("work continuation refused", "module", "conversation", "work_origin_id", cmd.WorkOriginID,
			"reason", "rollover_source", "rollover_command_id", cmd.RolloverCommandID,
			"source_operation_id", rollover.SourceOperationID, "previous_operation_id", cmd.PreviousOperationID)
		return admissionConflict("work_continuation_predecessor", "The rollover does not belong to the successor's predecessor.")
	}
	if rollover.Phase != "committed" || rollover.Successor == nil {
		return admissionConflict("work_continuation_rollover", "The exact predecessor rollover has not committed.")
	}
	successor := *rollover.Successor
	if successor.ConversationID != cmd.Target.ConversationID || successor.StandingAgentID != cmd.Target.StandingAgentID {
		return admissionConflict("work_continuation_target", "The successor target differs from the committed rollover.")
	}
	if workRolloverSettlementPending(rollover.CommandID) {
		return workRolloverSettlementRetry()
	}
	return nil
}

// validateWorkContinuation is the admission fence: the successor must follow
// the latest accepted invocation of its origin, at the next sequence, with the
// inbox batch it planned.
func (s *Store) validateWorkContinuation(ctx context.Context, cmd seam.WorkDispatchCommand) error {
	if err := validateWorkContinuationScope(ctx, cmd); err != nil {
		return err
	}
	work.mu.Lock()
	latest, ok := work.latestInvocationLocked(cmd.WorkOriginID)
	work.mu.Unlock()
	if !ok {
		return conversationMissing("work_invocation_missing")
	}
	if latest.Invocation.Sequence+1 != cmd.Sequence {
		return admissionConflict("work_continuation_order", "A prior successor invocation changed.")
	}
	if latest.OperationID != string(cmd.PreviousOperationID) {
		slog.Info("work continuation refused", "module", "conversation", "work_origin_id", cmd.WorkOriginID,
			"reason", "predecessor", "latest_operation_id", latest.OperationID, "previous_operation_id", cmd.PreviousOperationID)
		return admissionConflict("work_continuation_predecessor", "The successor does not follow the latest accepted invocation.")
	}
	items, sourceChanged, err := s.pendingInbox(ctx, cmd.Target.ConversationID, false)
	if err != nil {
		return err
	}
	if sourceChanged {
		return errInboxLifecycleChanged
	}
	return validatePendingInboxSnapshot(items, cmd.InboxItems, cmd.InboxBatch)
}
