package conversation

import (
	"context"
	"encoding/json"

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
	var phase, sourceOperation, successorJSON string
	if err := q.QueryRow(ctx, "SELECT phase,source_operation_id,COALESCE(successor_json,'') FROM conversation_context_rollovers WHERE command_id=?", cmd.RolloverCommandID).Scan(&phase, &sourceOperation, &successorJSON); err != nil {
		return err
	}
	var latestOperation string
	if err := q.QueryRow(ctx, "SELECT operation_id FROM (SELECT operation_id,1 sequence FROM work_invocations WHERE work_origin_id=? UNION ALL SELECT operation_id,sequence FROM work_continuation_invocations WHERE work_origin_id=?) ORDER BY sequence DESC LIMIT 1", cmd.WorkOriginID, cmd.WorkOriginID).Scan(&latestOperation); err != nil {
		return err
	}
	if latestOperation != string(cmd.PreviousOperationID) || sourceOperation != latestOperation {
		return admissionConflict("work_continuation_predecessor", "The successor does not follow the exact latest accepted invocation.")
	}
	if phase != "committed" || successorJSON == "" {
		return admissionConflict("work_continuation_rollover", "The exact predecessor rollover has not committed.")
	}
	var successor seam.ConversationCoordinate
	if err := json.Unmarshal([]byte(successorJSON), &successor); err != nil || successor.ConversationID != cmd.Target.ConversationID || successor.StandingAgentID != cmd.Target.StandingAgentID {
		return admissionConflict("work_continuation_target", "The successor target differs from the committed rollover.")
	}
	return nil
}

func (s *Store) validateWorkContinuationTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.WorkDispatchCommand, originalOperation seam.OpaqueID) error {
	if err := validateWorkContinuationScope(ctx, tx, cmd); err != nil {
		return err
	}
	var currentSequence int64
	if err := tx.QueryRow(ctx, "SELECT sequence FROM (SELECT 1 sequence FROM work_invocations WHERE work_origin_id=? UNION ALL SELECT sequence FROM work_continuation_invocations WHERE work_origin_id=?) ORDER BY sequence DESC LIMIT 1", cmd.WorkOriginID, cmd.WorkOriginID).Scan(&currentSequence); err != nil {
		return err
	}
	if currentSequence+1 != int64(cmd.Sequence) {
		return admissionConflict("work_continuation_order", "A prior successor invocation changed.")
	}
	var currentOperation string
	if err := tx.QueryRow(ctx, "SELECT operation_id FROM (SELECT operation_id,1 sequence FROM work_invocations WHERE work_origin_id=? UNION ALL SELECT operation_id,sequence FROM work_continuation_invocations WHERE work_origin_id=?) ORDER BY sequence DESC LIMIT 1", cmd.WorkOriginID, cmd.WorkOriginID).Scan(&currentOperation); err != nil {
		return err
	}
	if currentOperation != string(cmd.PreviousOperationID) || (currentOperation == string(originalOperation) && cmd.Sequence != 2) {
		return admissionConflict("work_continuation_predecessor", "The successor does not follow the latest accepted invocation.")
	}
	items, sourceChanged, err := s.pendingInboxTx(ctx, tx, cmd.Target.ConversationID, false)
	if err != nil {
		return err
	}
	if sourceChanged {
		return errInboxLifecycleChanged
	}
	if err = validatePendingInboxSnapshot(items, cmd.InboxItems, cmd.InboxBatch); err != nil {
		return err
	}
	return nil
}
