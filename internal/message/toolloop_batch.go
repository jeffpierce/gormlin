package message

// toolloop_batch.go runs ONE provider tool batch: the calls a single tool_use
// outcome asked for, inside one iteration of RunToolLoop (toolloop.go).
//
// Bug gormlin_bugs:426: the loop ran those calls one at a time, so a call that
// took no time waited behind a 21 s one (gormlin.log.jsonl 15:42:08 -- exec
// done 21276 ms, tool_search done 0 ms at the same instant). Independent calls
// now run concurrently. What stays in the model's original call order is
// everything the transcript depends on: the tool.started frames, the parts,
// and the repeated-failure observation.
//
// The exception is a batch that carries a turn-ending call. ToolResult.EndTurn
// means "the following calls did not run", which cannot be known before the
// call runs, so such a batch keeps the strict serial order and the not-run
// rule stays true. internal/tools/plan's PlanHandler is the only handler that
// sets EndTurn (internal/tools/plan/family.go).
//
// Concurrency rules:
//   - each call has its own callCtx, budget and writer stamp, derived from the
//     batch's ctx, so cancelling the turn cancels every call still in flight;
//   - stream emits are serialized on the sink's host-event lock (seqMu, the
//     lock toolloop_progress.go already uses), never the calls;
//   - a panic in one call is that call's error result, never the batch's;
//   - each call's tool.completed frame and its "message: tool call completed"
//     receipt are emitted when THAT call finishes, which is what makes the fix
//     visible in gormlin.log.jsonl.

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	plantool "github.com/jeffpierce/gormlin/internal/tools/plan"
)

const (
	batchModeParallel = "parallel"
	batchModeSerial   = "serial"
	// batchCauseTurnEnd is why a batch takes the serial path.
	batchCauseTurnEnd = "batch_carries_turn_ending_call"

	batchStopTurnEnded       = "turn_ended"
	batchStopRepeatedFailure = "repeated_failure"

	// The two not-run reasons are the exact text the model receives, so a
	// stopped call is never left without a result.
	notRunTurnEnded       = "Not run because an earlier tool call in this turn ended the turn."
	notRunRepeatedFailure = "Not run because the repeated failing tool call loop was stopped."
)

// toolBatchOutcome is one batch's contribution to the operation: the parts to
// append in call order, whether the loop must stop after this batch, and any
// host-side failure that ends the operation.
type toolBatchOutcome struct {
	parts   []seam.ContentBlock
	stopped bool
	err     error
}

// runToolBatch executes exactly one batch and returns its parts. outcome is
// only touched for the two order rules' LoopStopped mark, which the caller
// reads to decide whether to redispatch.
func (p ToolLoopParams) runToolBatch(ctx context.Context, calls []tools.ToolCall, iteration int, failures *toolFailureRun, outcome *ToolLoopOutcome, log *slog.Logger) toolBatchOutcome {
	mode, _ := p.scheduleBatch(ctx, calls, iteration, log)
	if mode == batchModeSerial {
		return p.runToolBatchSerial(ctx, calls, iteration, failures, outcome, log)
	}
	return p.runToolBatchParallel(ctx, calls, iteration, failures, outcome, log)
}

// scheduleBatch decides how one batch runs and records the decision. A batch
// of one call has no scheduling decision to witness, so only a multi-call
// batch gets the receipt.
func (p ToolLoopParams) scheduleBatch(ctx context.Context, calls []tools.ToolCall, iteration int, log *slog.Logger) (string, string) {
	mode, cause := batchModeParallel, ""
	for _, call := range calls {
		if call.Name == plantool.PlanToolName {
			mode, cause = batchModeSerial, batchCauseTurnEnd
			break
		}
	}
	if len(calls) < 2 {
		return mode, cause
	}
	names := make([]string, len(calls))
	for i, call := range calls {
		names[i] = safeToolLabel(call.Name)
	}
	attrs := []any{"decision_point", "tool_batch", "decision", mode, "batch_size", len(calls),
		"tools", strings.Join(names, ","), "iteration", iteration}
	if cause != "" {
		attrs = append(attrs, "cause", cause)
	}
	diag.Receipt(log).InfoContext(ctx, "message: tool batch scheduled", attrs...)
	return mode, cause
}

// runToolBatchSerial is the pre-426 ordering, kept exactly for a batch that
// carries a turn-ending call: each call starts only after the previous one
// finished, so EndTurn (and the repeated-failure stopper) can still skip the
// calls that have not started.
func (p ToolLoopParams) runToolBatchSerial(ctx context.Context, calls []tools.ToolCall, iteration int, failures *toolFailureRun, outcome *ToolLoopOutcome, log *slog.Logger) toolBatchOutcome {
	var parts []seam.ContentBlock
	for callIndex, call := range calls {
		if err := p.emitToolStartedOrdered(call); err != nil {
			return toolBatchOutcome{parts: parts, err: fmt.Errorf("tool.started retention: %w", err)}
		}
		exec := p.executeToolCall(ctx, *outcome, call, iteration, log)
		if exec.retentionErr != nil {
			return toolBatchOutcome{parts: parts, err: fmt.Errorf("tool.completed retention: %w", exec.retentionErr)}
		}
		parts = append(parts, toolCallBlock(call), toolResultBlock(exec.result))
		if exec.result.EndTurn && !exec.result.IsError {
			parts = appendNotRun(parts, calls[callIndex+1:], notRunTurnEnded)
			log.InfoContext(ctx, "message: tool call ended the turn", "module", string(seam.ModuleMessage), seam.LogKeyOperationID, string(p.OperationID),
				"tool_call_id", call.ID, "tool", call.Name, "skipped_calls", len(calls)-callIndex-1)
			outcome.LoopStopped = true
			return toolBatchOutcome{parts: parts, stopped: true}
		}
		repeats, stopLoop := failures.observe(call, exec.result)
		if stopLoop {
			parts = append(parts, seam.ContentBlock{Type: seam.ContentBlockText, Text: repeatedToolFailureNotice(call.Name, repeats)})
			parts = appendNotRun(parts, calls[callIndex+1:], notRunRepeatedFailure)
			logRepeatedFailureStop(ctx, p, call.Name, repeats, len(calls), log)
			outcome.LoopStopped = true
			return toolBatchOutcome{parts: parts, stopped: true}
		}
	}
	return toolBatchOutcome{parts: parts}
}

// runToolBatchParallel runs every call of the batch at once. The started
// frames go out first, in call order, before any call can finish; then each
// call reports as it completes.
func (p ToolLoopParams) runToolBatchParallel(ctx context.Context, calls []tools.ToolCall, iteration int, failures *toolFailureRun, outcome *ToolLoopOutcome, log *slog.Logger) toolBatchOutcome {
	for _, call := range calls {
		if err := p.emitToolStartedOrdered(call); err != nil {
			return toolBatchOutcome{err: fmt.Errorf("tool.started retention: %w", err)}
		}
	}
	executions := make([]toolCallExecution, len(calls))
	var wg sync.WaitGroup
	for index, call := range calls {
		wg.Add(1)
		go func(index int, call tools.ToolCall) {
			defer wg.Done()
			executions[index] = p.executeToolCall(ctx, *outcome, call, iteration, log)
		}(index, call)
	}
	wg.Wait()
	return p.assembleBatch(ctx, executions, failures, outcome, log)
}

// assembleBatch places a parallel batch's finished calls into parts, in call
// order, and applies the two order rules to their results. Every call in the
// batch already ran, so a rule can stop the loop after the batch but can never
// mark a call "not run": each call reports its real result.
func (p ToolLoopParams) assembleBatch(ctx context.Context, executions []toolCallExecution, failures *toolFailureRun, outcome *ToolLoopOutcome, log *slog.Logger) toolBatchOutcome {
	var parts []seam.ContentBlock
	stopCause, stopTool, stopRepeats := "", "", 0
	for _, exec := range executions {
		if exec.retentionErr != nil {
			// A result whose tool.completed frame was not retained must not enter
			// the accumulated row: the row and the stream would disagree. As in
			// the serial path, the batch stops here and the operation ends in
			// error -- the calls after it did run, but their frames cannot be
			// trusted either once the stream has refused one.
			return toolBatchOutcome{parts: parts, err: fmt.Errorf("tool.completed retention: %w", exec.retentionErr)}
		}
		parts = append(parts, toolCallBlock(exec.call), toolResultBlock(exec.result))
		if stopCause != "" {
			continue // already stopping; the remaining calls ran and still report
		}
		if exec.result.EndTurn && !exec.result.IsError {
			stopCause, stopTool = batchStopTurnEnded, exec.call.Name
			continue
		}
		if repeats, stopLoop := failures.observe(exec.call, exec.result); stopLoop {
			stopCause, stopTool, stopRepeats = batchStopRepeatedFailure, exec.call.Name, repeats
		}
	}
	switch stopCause {
	case batchStopTurnEnded:
		// Unreachable for today's catalog (the only turn-ending call is plan,
		// and a batch carrying it is serial). Kept honest for a future
		// turn-ending tool: say the calls already ran instead of inventing a
		// not-run mark for a call that produced a result.
		diag.Receipt(log).InfoContext(ctx, "message: tool batch ended the turn after the batch ran",
			"decision_point", "tool_batch", "decision", "stop_redispatch", "cause", "turn_ended_in_parallel_batch",
			"tool", safeToolLabel(stopTool), "calls_ran", len(executions))
	case batchStopRepeatedFailure:
		parts = append(parts, seam.ContentBlock{Type: seam.ContentBlockText, Text: repeatedToolFailureNotice(stopTool, stopRepeats)})
		logRepeatedFailureStop(ctx, p, stopTool, stopRepeats, len(executions), log)
	default:
		return toolBatchOutcome{parts: parts}
	}
	outcome.LoopStopped = true
	return toolBatchOutcome{parts: parts, stopped: true}
}

// logRepeatedFailureStop is the stopper's receipt for both orderings.
func logRepeatedFailureStop(ctx context.Context, p ToolLoopParams, toolName string, repeats, batchSize int, log *slog.Logger) {
	diag.Receipt(log).InfoContext(ctx, "message: repeated failing tool call stopped",
		"module", string(seam.ModuleMessage), seam.LogKeyOperationID, string(p.OperationID), "decision_point", "tool_round",
		"decision", "stop_redispatch", "cause", "identical_tool_failure_repeated",
		"tool", safeToolLabel(toolName), "repeated_count", repeats, "threshold", repeatedToolFailureLimit,
		"calls_in_batch", batchSize)
}
