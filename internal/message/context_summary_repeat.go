package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// opSummary is the checkpoint an operation saved for a manual summary request.
// A manual summary covers everything the operation held, so until a tool result
// or a delivered input reaches the operation, summarizing again would only
// summarize that summary and lose more of what it kept. A repeated request in
// that window is answered with the saved checkpoint instead.
type opSummary struct {
	checkpoint seam.ContextCheckpointFact
	answered   map[seam.OpaqueID]bool // summarize calls answered with this checkpoint
	workAdded  bool
}

// RequestSummarizeCompaction asks for a summary before the operation's next
// provider request. When the operation already saved a manual summary and
// nothing has reached it since, it returns that checkpoint and asks for nothing.
func (a *Authority) RequestSummarizeCompaction(ctx context.Context, operationID seam.OpaqueID, callID string) (*seam.ContextCheckpointFact, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	op := a.inFlight[operationID]
	if op == nil || op.terminal {
		a.mu.Unlock()
		a.log.Warn("message: summary request names no active operation", "module", "message", "operation_id", operationID,
			"tool_call_id", callID, "decision", "reject", "cause", "operation_not_active", "effect", "no summary was requested")
		return nil, errors.New("summary compaction must name the caller's active operation")
	}
	saved, conversation, trace := op.summary, op.conversationID, op.traceID
	var answer *seam.ContextCheckpointFact
	cause, repeats := "no_manual_summary_saved_in_operation", 0
	if saved != nil && !saved.workAdded {
		saved.answered[seam.OpaqueID(callID)] = true
		fact := saved.checkpoint
		answer, cause, repeats = &fact, "nothing_added_since_checkpoint", len(saved.answered)
	} else {
		op.forceContextSummary = true
		if saved != nil {
			cause = "work_added_since_checkpoint"
		}
	}
	checkpointID := seam.OpaqueID("")
	if saved != nil {
		checkpointID = saved.checkpoint.ID
	}
	a.mu.Unlock()
	if answer != nil {
		a.log.Info("message: summary request answered with the operation's saved checkpoint", "module", "message", "receipt", true,
			"operation_id", operationID, seam.LogKeyTraceID, trace, "conversation_id", conversation, "tool_call_id", callID,
			"decision", "answer_with_saved_checkpoint", "cause", cause, "checkpoint_id", answer.ID,
			"covered_generation", answer.CoveredGeneration, "covered_working_sequence", answer.CoveredWorkingSequence,
			"repeat_requests", repeats)
		return answer, nil
	}
	a.log.Info("message: summary requested before the next provider request", "module", "message", "receipt", true,
		"operation_id", operationID, seam.LogKeyTraceID, trace, "conversation_id", conversation, "tool_call_id", callID,
		"decision", "summarize_before_next_request", "cause", cause, "prior_checkpoint_id", checkpointID)
	return nil, nil
}

// recordSummaryCheckpoint keeps a manual summary for repeated requests. An
// automatic summary keeps a recent tail out of the summary, so a later request
// still has something to summarize and is never answered with it.
func (a *Authority) recordSummaryCheckpoint(op *opState, created seam.ContextCheckpoint, manual bool) {
	a.mu.Lock()
	op.summary = nil
	if manual {
		op.summary = &opSummary{checkpoint: *created.HostFact(), answered: map[seam.OpaqueID]bool{}}
	}
	a.mu.Unlock()
	decision, cause := "summarize_each_request", "automatic_summary_keeps_a_tail"
	if manual {
		decision, cause = "answer_repeats_until_work_added", "manual_summary_covers_the_operation"
	}
	a.log.Debug("message: summary checkpoint recorded for repeated requests", "module", "message",
		"operation_id", op.operationID, "conversation_id", created.ConversationID, "checkpoint_id", created.ID,
		"manual", manual, "decision", decision, "cause", cause)
}

// noteSummaryRoundWork marks work added after the saved summary when a tool
// round returns a result for any call other than a summarize request that the
// saved summary answered.
func (a *Authority) noteSummaryRoundWork(op *opState, blocks []seam.ContentBlock) {
	a.mu.Lock()
	saved := op.summary
	unanswered, found := seam.OpaqueID(""), false
	for _, block := range blocks {
		if saved != nil && block.Type == seam.ContentBlockToolResult && block.ToolResult != nil && !saved.answered[block.ToolResult.ToolCallID] {
			unanswered, found = block.ToolResult.ToolCallID, true
			break
		}
	}
	a.mu.Unlock()
	if found {
		a.noteSummaryWork(op, "tool_result", unanswered)
	}
}

// noteSummaryWork ends answering repeated requests with the saved summary:
// the operation now holds something that summary does not cover.
func (a *Authority) noteSummaryWork(op *opState, cause string, callID seam.OpaqueID) {
	a.mu.Lock()
	saved := op.summary
	changed := saved != nil && !saved.workAdded
	if changed {
		saved.workAdded = true
	}
	a.mu.Unlock()
	if changed {
		a.log.Debug("message: work added after the operation's saved summary", "module", "message",
			"operation_id", op.operationID, "checkpoint_id", saved.checkpoint.ID, "cause", cause, "tool_call_id", callID,
			"decision", "summarize_on_next_request")
	}
}
