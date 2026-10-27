package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateWorkContinuationScope(ctx context.Context, q catalogReader, cmd seam.WorkDispatchCommand) error {
	if cmd.Sequence < 2 || cmd.PreviousOperationID == "" || cmd.RolloverCommandID == "" {
		return admissionProtocol("work_continuation_shape", "The successor invocation is missing its rollover coordinates.")
	}
	if err := requireNoWorkOperatorStop(ctx, q, cmd.WorkOriginID); err != nil {
		return err
	}
	rollover, err := readContextRolloverTx(ctx, nil, cmd.RolloverCommandID)
	if err != nil {
		return err
	}
	work.mu.Lock()
	latest, ok := work.latestInvocationLocked(cmd.WorkOriginID)
	work.mu.Unlock()
	if !ok {
		return conversationMissing("work_invocation_missing")
	}
	if latest.OperationID != string(cmd.PreviousOperationID) || string(rollover.SourceOperationID) != latest.OperationID {
		slog.Info("work continuation refused", "module", "conversation", "work_origin_id", cmd.WorkOriginID,
			"reason", "predecessor", "latest_operation_id", latest.OperationID, "previous_operation_id", cmd.PreviousOperationID)
		return admissionConflict("work_continuation_predecessor", "The successor does not follow the exact latest accepted invocation.")
	}
	if rollover.Phase != "committed" || rollover.Successor == nil {
		return admissionConflict("work_continuation_rollover", "The exact predecessor rollover has not committed.")
	}
	successor := *rollover.Successor
	if successor.ConversationID != cmd.Target.ConversationID || successor.StandingAgentID != cmd.Target.StandingAgentID {
		return admissionConflict("work_continuation_target", "The successor target differs from the committed rollover.")
	}
	return nil
}

func (s *Store) validateWorkContinuationTx(ctx context.Context, _ *ledger.WriteTx, cmd seam.WorkDispatchCommand, originalOperation seam.OpaqueID) error {
	if err := validateWorkContinuationScope(ctx, nil, cmd); err != nil {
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
	if latest.OperationID != string(cmd.PreviousOperationID) || (latest.OperationID == string(originalOperation) && cmd.Sequence != 2) {
		return admissionConflict("work_continuation_predecessor", "The successor does not follow the latest accepted invocation.")
	}
	items, sourceChanged, err := s.pendingInboxTx(ctx, nil, cmd.Target.ConversationID, false)
	if err != nil {
		return err
	}
	if sourceChanged {
		return errInboxLifecycleChanged
	}
	return validatePendingInboxSnapshot(items, cmd.InboxItems, cmd.InboxBatch)
}
