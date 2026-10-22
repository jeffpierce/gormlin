package conversation

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A committed predecessor is the completed source's OUTPUT coordinate. Its
// accepted INPUT coordinate and immutable earlier command plan stay distinct.
func qualifyWorkInvocationChainTx(ctx context.Context, q catalogReader, key string, selected *workInvocationStored, fileStores ...*TranscriptFiles) error {
	var previous workInvocationStored
	for sequence := uint64(1); sequence <= selected.Invocation.Sequence; sequence++ {
		var operation seam.OpaqueID
		err := q.QueryRow(ctx, `SELECT operation_id FROM (
		 SELECT operation_id,1 sequence FROM work_invocations WHERE work_origin_id=?
		 UNION ALL SELECT operation_id,sequence FROM work_continuation_invocations WHERE work_origin_id=?
		) WHERE sequence=?`, selected.Invocation.WorkOriginID, selected.Invocation.WorkOriginID, sequence).Scan(&operation)
		if err != nil {
			return admissionProtocol("invocation_chain", "The recorded work invocation chain is incomplete.")
		}
		current, err := readInvocationTx(ctx, q, key, selected.Invocation.WorkOriginID, false, operation)
		if err != nil {
			return err
		}
		if current.Invocation.Sequence != sequence {
			return admissionProtocol("invocation_chain", "The recorded work invocation sequence is inconsistent.")
		}
		if sequence == 1 {
			var kind string
			var child, standing sql.NullString
			if err = q.QueryRow(ctx, "SELECT origin_kind,child_conversation_id,child_standing_agent_id FROM work_origins WHERE work_origin_id=? AND producer_key=?", current.Invocation.WorkOriginID, key).Scan(&kind, &child, &standing); err != nil {
				return err
			}
			if kind == "child" && (child.String != string(current.Invocation.Accepted.ConversationID) || standing.String != string(current.Invocation.Accepted.StandingAgentID)) {
				return admissionProtocol("invocation_child_scope", "The first invocation differs from its immutable child origin.")
			}
		}
		if sequence > 1 {
			if err = qualifyWorkInvocationLinkTx(ctx, q, previous, current, fileStores...); err != nil {
				return err
			}
		}
		previous = current
	}
	if previous.OperationID != selected.OperationID {
		return admissionProtocol("invocation_chain", "The selected operation is outside its recorded work chain.")
	}
	return nil
}

func qualifyWorkInvocationLinkTx(ctx context.Context, q catalogReader, previous, current workInvocationStored, fileStores ...*TranscriptFiles) error {
	before, next := previous.Invocation, current.Invocation
	beforeTarget, nextTarget := acceptedInvocationTarget(before), acceptedInvocationTarget(next)
	if next.Command.PreviousOperationID != before.Accepted.OperationID || next.Command.RolloverCommandID == "" ||
		next.Sequence != before.Sequence+1 || next.WorkOriginID != before.WorkOriginID {
		return admissionProtocol("invocation_predecessor", "The successor does not follow its exact accepted predecessor.")
	}
	record, err := readContextRolloverTx(ctx, q, next.Command.RolloverCommandID)
	if err != nil {
		return err
	}
	if record.Phase != "committed" || record.SourceOperationID != before.Accepted.OperationID || record.Successor == nil ||
		record.Writer.Kind != seam.WriterKindWork || record.Writer.OperationID != string(before.Accepted.OperationID) ||
		record.Writer.Principal != string(before.Accepted.StandingAgentID) ||
		record.SessionMemoryRef == "" || record.HandoffMemoryRef == "" || record.Bootstrap == "" {
		return admissionProtocol("invocation_rollover", "The work successor has no qualified committed handoff.")
	}
	if err = readOriginalWorkResultTx(ctx, q, &previous, fileStores...); err != nil {
		return err
	}
	if previous.Invocation.Result == nil || previous.Invocation.Result.Outcome != seam.OutcomeCompleted || previous.Invocation.Active || previous.Invocation.State != "completed" {
		return admissionProtocol("invocation_closeout", "The handoff source has not durably completed.")
	}
	terminal := previous.Invocation.Result
	var output int
	if err = q.QueryRow(ctx, `SELECT count(*) FROM operations o
	 JOIN messages m ON m.message_id=o.message_id AND m.conversation_id=o.conversation_id AND m.role='assistant'
	 JOIN conversation_heads h ON h.conversation_id=o.conversation_id AND h.message_id=m.message_id
	 WHERE o.operation_id=? AND o.state='completed' AND h.head_id=? AND h.generation=?`, before.Accepted.OperationID, record.Predecessor.HeadID, record.Predecessor.Generation).Scan(&output); err != nil {
		return err
	}
	if output != 1 || terminal.ConversationID != record.Predecessor.ConversationID ||
		terminal.ConversationHeadID != record.Predecessor.HeadID || terminal.ConversationGeneration != record.Predecessor.Generation {
		return admissionProtocol("invocation_closeout_output", "The committed predecessor is not the source operation's retained terminal output.")
	}
	var raw string
	if err = q.QueryRow(ctx, "SELECT request_json FROM conversation_context_rollovers WHERE command_id=?", record.CommandID).Scan(&raw); err != nil {
		return err
	}
	var saved struct{ Request seam.ContextRolloverStart }
	if len(raw) > maxJournalPayload || json.Unmarshal([]byte(raw), &saved) != nil ||
		saved.Request.SourceOperationID != before.Accepted.OperationID || saved.Request.ExpectedHeadID != beforeTarget.HeadID ||
		saved.Request.ExpectedGeneration != beforeTarget.Generation || saved.Request.Attachment.ConversationID != beforeTarget.ConversationID {
		return admissionProtocol("invocation_closeout_request", "The handoff request does not name the accepted predecessor input.")
	}
	owned, err := rolloverOwnsParentCoordinateTx(ctx, q, record, beforeTarget)
	if err != nil {
		return err
	}
	if !owned || record.Successor.ConversationID != nextTarget.ConversationID ||
		record.Successor.StandingAgentID != nextTarget.StandingAgentID || nextTarget.StandingAgentID != beforeTarget.StandingAgentID {
		return admissionProtocol("invocation_closeout_target", "The handoff source output or successor identity is inconsistent.")
	}
	// Admission can rebase the successor after other retained turns. Its exact
	// accepted Target must remain retained; never substitute a current Main head.
	var retained int
	if err = q.QueryRow(ctx, "SELECT count(*) FROM conversation_heads WHERE conversation_id=? AND head_id=? AND generation=?", nextTarget.ConversationID, nextTarget.HeadID, nextTarget.Generation).Scan(&retained); err != nil {
		return err
	}
	if retained != 1 || nextTarget.Generation < record.Successor.Generation {
		return admissionProtocol("invocation_successor_head", "The accepted successor head is not retained.")
	}
	var bootstrapCommand seam.OpaqueID
	var bootstrap string
	if err = q.QueryRow(ctx, "SELECT command_id,content FROM conversation_context_bootstraps WHERE successor_conversation_id=?", nextTarget.ConversationID).Scan(&bootstrapCommand, &bootstrap); err != nil {
		return err
	}
	if bootstrapCommand != record.CommandID || bootstrap != record.Bootstrap {
		return admissionProtocol("invocation_bootstrap", "The successor bootstrap does not match its committed handoff.")
	}
	return nil
}

func acceptedInvocationTarget(inv seam.WorkInvocation) seam.ConversationCoordinate {
	a := inv.Accepted
	return seam.ConversationCoordinate{ConversationID: a.ConversationID, StandingAgentID: a.StandingAgentID,
		HeadID: a.ConversationHeadID, Generation: a.ExpectedConversationGeneration}
}
