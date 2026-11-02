package message

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// toolloop.go is the host-side tool round-trip: what dispatch.go's worker
// calls when a provider turn ends by asking for one or more tools instead of
// completing. It is the SOLE OWNER of that round-trip inside internal/message;
// dispatch.go's hook (applied by the wave-4 join) is its only caller.
//
// JOIN CORRECTION (wave-4, code wins over the leaf brief): the SEAM GAP note
// this file originally carried claimed seam had no StopReason/ToolCalls. That
// was stale — the seam-toolcall leaf landed seam.StopReason, seam.ToolCall,
// and both fields on seam.DispatchOutcome (internal/seam/ports.go:69-76,
// internal/seam/tools.go) BEFORE this leaf merged. The local StopReason and
// ToolLoopOutcome below are retained as the loop's own view (the landed tests
// exercise them), and dispatch.go's hook converts at the call site:
// seam.StopReason -> StopReason (same string values) and seam.ToolCall ->
// tools.ToolCall (ID narrows from OpaqueID to string). The conversion lives
// in dispatch.go's toolCallsForRegistry.

// StopReason is the provider turn's stop reason as this loop reads it. The
// values are exactly seam.StopReason's; dispatch.go converts at the seam.
type StopReason string

const (
	StopReasonToolUse StopReason = "tool_use"
	StopReasonEndTurn StopReason = "end_turn"
)

// ToolLoopOutcome is seam.DispatchOutcome plus the two fields the tool round
// -trip needs and seam does not yet carry (see the SEAM GAP note above).
type ToolLoopOutcome struct {
	seam.DispatchOutcome
	StopReason     StopReason
	ToolCalls      []tools.ToolCall
	LoopStopped    bool
	UsageAttemptID seam.OpaqueID
	// Model and Route are the admitted attempt's vendor model and route, read
	// from the usage attribution at admission (usage.go). Empty when no usage
	// admission happened.
	Model, Route string
}

// The tool round-trip has NO iteration cap (Jeff's ruling, 2026-09-24, for
// 1.0). The former hardcoded 8-round limit (ERR-TOOL-ITERATIONS) killed
// ordinary agentic work mid-task. An operation now runs until the provider
// stops requesting tools, the operator cancels/stops it, or a real failure
// (provider, context window, retention) ends it. If the agent-management
// tools prove insufficient in practice, revisit with evidence. Historical
// transcripts may still carry tool_iterations_exceeded; the frontend's
// typedErrorOf keeps rendering those.

// Redispatch re-issues the SAME operation's provider turn with the
// accumulated tool_call/tool_result parts appended, and returns the next
// outcome. dispatch.go's hook constructs one closing over the adapter,
// seam.DispatchRequest, and wrapped *sequencedSink it already resolved for
// this operation; RunToolLoop itself never resolves an adapter, a binding,
// or a credential.
type Redispatch func(ctx context.Context, parts []seam.ContentBlock) (ToolLoopOutcome, error)

// ToolLoopParams bundles what RunToolLoop needs from one dispatch call's
// scope, beyond the outcome it is looping on.
type ToolLoopParams struct {
	// OperationID and MessageID are stamped onto every log line and
	// stream event this loop emits.
	OperationID seam.OpaqueID
	MessageID   seam.OpaqueID
	// Sink is the operation's sequenced stream sink. RunToolLoop emits
	// tool.started and tool.completed through it, in order, with the next
	// sequence number after whatever the provider turn already emitted.
	Sink *sequencedSink
	// Registry is the host tool catalog RunToolLoop executes every
	// ToolCall against.
	Registry *tools.Registry
	// CallTimeout is an explicit caller-supplied budget for one tool call.
	// Zero leaves the operation context as the only lifetime boundary.
	CallTimeout time.Duration
	// Redispatch re-issues the operation once this iteration's tool
	// results are appended to parts.
	Redispatch Redispatch
	// BeforeRedispatch runs after every tool result was retained and before
	// the next provider request. The common conversation inbox owns this boundary.
	BeforeRedispatch func(context.Context, []seam.ContentBlock, seam.DispatchOutcome) error
	Log              *slog.Logger
	// Loader answers tool_search calls (deferred tool loading); nil when the
	// operation defers nothing, in which case tool_search is an unknown tool.
	Loader *toolload.Set
}

// RunToolLoop drains one or more tool round-trips for a single operation
// generation.
//
// For every ToolCall in the current outcome, in order, it:
//  1. emits gormlin.message.stream.v1 tool.started to p.Sink;
//  2. runs the call through p.Registry with a per-call timeout
//     (p.callTimeout());
//  3. emits tool.completed with the resulting ToolResult -- a failed tool
//     call is ToolResult{IsError:true} carrying the error text, never a
//     dropped call, because tools.Registry.Run itself never drops one;
//  4. appends the tool_call and tool_result content blocks to parts, in that
//     order.
//
// It then calls p.Redispatch with the accumulated parts so the SAME
// operation's provider turn continues with every tool result seen so far,
// not just this iteration's. It repeats while the returned outcome's
// StopReason is StopReasonToolUse and stops as soon as it is not. There is no
// iteration cap; cancellation and real failures are the only other exits.
//
// Cancel is honored between iterations: ctx is dispatchCtx, the same context
// Authority.Cancel cancels for an in-flight operation (dispatch.go's
// existing in-flight branch), so RunToolLoop checks ctx.Err() before it
// starts a new iteration's tool calls or redispatch, and never starts one
// once cancellation has landed.
//
// parts accumulates across every iteration and is returned regardless of
// outcome, so a caller that stops early on an error still has whatever the
// loop produced. The caller commits it as the ONE assistant content row for
// this operation generation (D2: no schema change, one assistant row per
// generation) -- RunToolLoop itself never calls seam.MessageStore.
func RunToolLoop(ctx context.Context, p ToolLoopParams, initial ToolLoopOutcome) (ToolLoopOutcome, []seam.ContentBlock, error) {
	log := p.Log
	if log == nil {
		log = slog.Default()
	}

	outcome := initial
	var parts []seam.ContentBlock
	var failures toolFailureRun

	for iteration := 1; outcome.StopReason == StopReasonToolUse; iteration++ {
		// Cancel-between-iterations: dispatchCtx may have been cancelled by
		// Authority.Cancel while the previous iteration's redispatch was
		// running. Honor it before this iteration's tool calls begin,
		// mirroring dispatch.go's own cancel-before-start rule (C1) applied
		// per round-trip instead of per operation.
		if err := ctx.Err(); err != nil {
			return outcome, parts, seam.TypedError{
				Code: seam.CodeCancelled, Phase: seam.PhaseCancellation,
				Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
				Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
				Message: "tool loop cancelled between iterations",
				UnderlyingCause: seam.UnderlyingCause{
					Source: "internal/message.RunToolLoop", Type: "context_cancelled", Message: err.Error(),
				},
			}
		}

		loopStopped := false
		for callIndex, call := range outcome.ToolCalls {
			started := time.Now()

			if err := emitToolStarted(p.Sink, p.MessageID, call); err != nil {
				return outcome, parts, fmt.Errorf("tool.started retention: %w", err)
			}

			callCtx := ctx
			cancel := func() {}
			if p.CallTimeout > 0 && !p.Registry.IsOperatorWait(call.Name) && !toolOwnsExecutionDeadline(call.Name) {
				callCtx, cancel = context.WithTimeout(ctx, p.CallTimeout)
			}
			// One completion point: the call's usage attempt, tool call id and the
			// admitted attempt's model and route become the Palace writer stamp.
			callCtx = tools.WithCallWriter(callCtx, tools.ExecutionContextFrom(callCtx), outcome.UsageAttemptID, call.ID, outcome.Model, outcome.Route)
			result, runErr := p.runCall(callCtx, call, iteration)
			cancel()
			if runErr != nil {
				// Registry.Run's own contract never returns a non-nil error
				// for a registered handler's failure -- that becomes
				// IsError:true instead. A non-nil err here would be a
				// host-side fault Run could not turn into a result; convert
				// it the same way regardless, so a call is never dropped.
				result = tools.ToolResult{ToolCallID: call.ID, Content: runErr.Error(), IsError: true}
			}

			duration := time.Since(started)
			result, oversize := oversizeToolResult(call, result)
			if oversize {
				log.WarnContext(ctx, "message: tool result exceeds the frame retention bound; returned to the model as a tool error",
					"module", string(seam.ModuleMessage), seam.LogKeyOperationID, string(p.OperationID),
					"tool_call_id", call.ID, "tool", call.Name, "cause", result.Content)
			}
			retentionErr := emitToolCompleted(p.Sink, p.MessageID, call, result)
			summary := tools.SummarizeToolCall(call.Name, call.Arguments)
			errorCode, cause := toolReceiptFailure(call.Name, result)
			decision := "completed"
			if result.IsError {
				decision = "failed"
			}
			attrs := []any{"module", string(seam.ModuleMessage)}
			// An absent identifier is omitted, never replaced by a placeholder.
			if p.OperationID != "" {
				attrs = append(attrs, seam.LogKeyOperationID, string(p.OperationID))
			}
			if call.ID != "" {
				attrs = append(attrs, "tool_call_id", call.ID)
			}
			attrs = append(attrs, "tool", call.Name, "action", receiptAction(call.Name, summary.Action),
				"decision", decision, "cause", cause, "usage_attempt_id", string(outcome.UsageAttemptID),
				"iteration", iteration, "duration_ms", duration.Milliseconds(), "is_error", result.IsError,
				"tool_execution_completed", true, "tool_completed_retained", retentionErr == nil)
			if result.IsError {
				attrs = appendRefusalCause(append(attrs, "error_code", errorCode), result)
			}
			if retentionErr != nil {
				attrs = append(attrs, "retention_error", retentionErr.Error())
			}
			// This receipt is emitted after the host call has returned and after
			// the stream retention attempt. Preserve those two facts separately:
			// a sink failure cannot erase evidence that the tool ran, and a result
			// is never called retained until tool.completed was accepted.
			diag.Receipt(log).InfoContext(ctx, "message: tool call completed", attrs...)
			if retentionErr != nil {
				return outcome, parts, fmt.Errorf("tool.completed retention: %w", retentionErr)
			}

			parts = append(parts, toolCallBlock(call), toolResultBlock(result))
			if result.EndTurn && !result.IsError {
				parts = appendNotRun(parts, outcome.ToolCalls[callIndex+1:], "Not run because an earlier tool call in this turn ended the turn.")
				log.InfoContext(ctx, "message: tool call ended the turn", "module", string(seam.ModuleMessage), seam.LogKeyOperationID, string(p.OperationID),
					"tool_call_id", call.ID, "tool", call.Name, "skipped_calls", len(outcome.ToolCalls)-callIndex-1)
				outcome.LoopStopped, loopStopped = true, true
				break
			}
			repeats, stopLoop := failures.observe(call, result)
			if stopLoop {
				notice := repeatedToolFailureNotice(call.Name, repeats)
				parts = append(parts, seam.ContentBlock{Type: seam.ContentBlockText, Text: notice})
				parts = appendNotRun(parts, outcome.ToolCalls[callIndex+1:], "Not run because the repeated failing tool call loop was stopped.")
				diag.Receipt(log).InfoContext(ctx, "message: repeated failing tool call stopped",
					"module", string(seam.ModuleMessage), seam.LogKeyOperationID, string(p.OperationID), "decision_point", "tool_round",
					"decision", "stop_redispatch", "cause", "identical_tool_failure_repeated",
					"tool", safeToolLabel(call.Name), "repeated_count", repeats, "threshold", repeatedToolFailureLimit)
				outcome.LoopStopped = true
				loopStopped = true
				break
			}
		}

		if p.BeforeRedispatch != nil {
			if err := p.BeforeRedispatch(ctx, parts, outcome.DispatchOutcome); err != nil {
				return outcome, parts, err
			}
		}
		if loopStopped {
			outcome.StopReason = StopReasonEndTurn
			outcome.ToolCalls = nil
			outcome.TerminalEventType = seam.StreamMessageCompleted
			return outcome, parts, nil
		}
		// The boundary may have retained a real tool result while cancellation
		// landed. Fence the next provider effect before Redispatch; the second
		// check inside dispatchWithUsage closes the race after this check.
		if err := ctx.Err(); err != nil {
			if err == context.Canceled {
				return outcome, parts, cancelledError("internal/message.RunToolLoop")
			}
			return outcome, parts, err
		}
		next, err := p.Redispatch(ctx, parts)
		if err != nil {
			return next, parts, err
		}
		outcome = next
	}

	return outcome, parts, nil
}

// nextSequence returns the sequence number RunToolLoop's next Emit call must
// use: sequencedSink.Emit refuses anything but the exact next value
// (sink.go), and lastSequence() is the only way to learn what that is
// without reaching into the sink's own unexported counter.
func nextSequence(sink *sequencedSink) int64 {
	if last := sink.lastSequence(); last != nil {
		return *last + 1
	}
	return 0
}

// The stream emit helpers (emitToolStarted, emitToolCompleted) and the
// registry-to-seam block conversions (toolCallBlock, toolResultBlock,
// resultContentBlocks) live in toolblocks.go — split by the wave-5a join for
// the 300-line house limit.

// ---------------------------------------------------------------------------
// dispatch.go HOOK — APPLIED by the wave-4 join. The hook sits in
// runDispatch immediately after the first adapter.Dispatch return, converts
// seam.DispatchOutcome's StopReason/ToolCalls into this loop's local shapes
// (toolCallsForRegistry), appends only the parts delta on each redispatch,
// and folds the loop's accumulated parts plus the sink's coalesced text into
// the ONE assistant row commitCompleted persists (receipt.go). Authority
// carries the registry as toolRegistry (authority.go Config.Tools).
// ---------------------------------------------------------------------------
