package message

// toolloop_call.go — one tool call's execution, shared by both batch
// orderings in toolloop_batch.go: its own context and budget, the guarded
// run, the retained tool.completed frame and its "message: tool call
// completed" receipt. Split out of toolloop.go for the 300-line house limit.
//
// Bug gormlin_bugs:426 is why this is a separate concern: several calls of one
// batch may run this code at the same time, so everything that touches a
// shared sink or a shared log goes through a lock and everything else is
// per-call state.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// toolCallExecution is one finished call, held in call order until the batch
// assembles its parts (toolloop_batch.go).
type toolCallExecution struct {
	call         tools.ToolCall
	result       tools.ToolResult
	retentionErr error
}

// callContext gives one call its own lifetime and Palace writer stamp: the
// batch's ctx (so cancelling the turn cancels every call still running), the
// operator-configured budget, and the admitted attempt's writer identity.
func (p ToolLoopParams) callContext(ctx context.Context, call tools.ToolCall, outcome ToolLoopOutcome) (context.Context, context.CancelFunc) {
	callCtx := ctx
	cancel := context.CancelFunc(func() {})
	if p.CallTimeout > 0 && !p.Registry.IsOperatorWait(tools.WaitSubject(call)) && !toolOwnsExecutionDeadline(call.Name) {
		callCtx, cancel = context.WithTimeout(ctx, p.CallTimeout)
	}
	// One completion point: the call's usage attempt, tool call id and the
	// admitted attempt's model and route become the Palace writer stamp.
	callCtx = tools.WithCallWriter(callCtx, tools.ExecutionContextFrom(callCtx), outcome.UsageAttemptID, call.ID, outcome.Model, outcome.Route)
	return callCtx, cancel
}

// executeToolCall runs one call to completion and retains its frame, timing and
// receipt. Safe to run from several goroutines at once: the registry lookup is
// guarded by the registry, the stream emit is serialized on the sink's
// host-event lock, and slog handlers are goroutine-safe.
func (p ToolLoopParams) executeToolCall(ctx context.Context, outcome ToolLoopOutcome, call tools.ToolCall, iteration int, log *slog.Logger) toolCallExecution {
	started := time.Now()
	callCtx, cancel := p.callContext(ctx, call, outcome)
	result, runErr, panicked := p.runCallGuarded(callCtx, call, iteration, log)
	cancel()
	if panicked != nil {
		// A handler panic is this call's failure, never the batch's: the other
		// calls of the batch keep their own results. The panic value goes to
		// the operator-facing error and a receipt, redacted and truncated like
		// any other tool failure cause.
		cause := safeToolErrorCause(fmt.Sprint(panicked))
		result = tools.ToolResult{ToolCallID: call.ID, IsError: true,
			Content: fmt.Sprintf("The %s tool call panicked and was stopped: %s", safeToolLabel(call.Name), cause)}
		runErr = nil
		diag.Receipt(log).ErrorContext(ctx, "message: tool call panicked",
			"decision_point", "tool_round", "decision", "panic_as_error_result",
			"tool", safeToolLabel(call.Name), "tool_call_id", call.ID, "cause", cause, "iteration", iteration)
	}
	if runErr != nil {
		// Registry.Run's own contract never returns a non-nil error for a
		// registered handler's failure -- that becomes IsError:true instead. A
		// non-nil err here would be a host-side fault Run could not turn into a
		// result; convert it the same way regardless, so a call is never
		// dropped.
		result = tools.ToolResult{ToolCallID: call.ID, Content: runErr.Error(), IsError: true}
	}

	duration := time.Since(started)
	result = withToolTiming(result, started, duration)
	result, oversize, retentionErr := p.retainToolCompleted(call, result)
	if oversize {
		log.WarnContext(ctx, "message: tool result cannot be retained in one frame; returned to the model as a tool error",
			"module", string(seam.ModuleMessage), seam.LogKeyOperationID, string(p.OperationID),
			"tool_call_id", call.ID, "tool", call.Name, "cause", result.Content)
	}
	// This receipt is emitted after the host call has returned and after the
	// stream retention attempt. Preserve those two facts separately: a sink
	// failure cannot erase evidence that the tool ran, and a result is never
	// called retained until tool.completed was accepted.
	p.logToolCompleted(ctx, outcome, call, result, duration, iteration, retentionErr, log)
	return toolCallExecution{call: call, result: result, retentionErr: retentionErr}
}

// runCallGuarded runs one call and turns a handler panic into that call's
// failure instead of letting it escape the batch.
func (p ToolLoopParams) runCallGuarded(ctx context.Context, call tools.ToolCall, iteration int, log *slog.Logger) (result tools.ToolResult, err error, panicked any) {
	defer func() {
		panicked = recover()
	}()
	result, err = p.runCallWithProgress(ctx, call, iteration, log)
	return result, err, nil
}

// retainToolCompleted prepares and retains one call's tool.completed frame.
// nextSequence and emitPrepared are one step under the sink's host-event lock
// (the same lock host status events and tool progress take): two calls
// finishing at the same moment must not claim the same sequence number.
func (p ToolLoopParams) retainToolCompleted(call tools.ToolCall, result tools.ToolResult) (tools.ToolResult, bool, error) {
	p.Sink.seqMu.Lock()
	defer p.Sink.seqMu.Unlock()
	result, event, oversize := prepareToolCompleted(p.Sink, p.MessageID, call, result)
	return result, oversize, p.Sink.emitPrepared(event)
}

// emitToolStartedOrdered emits one call's tool.started frame under the same
// host-event lock, so a batch's started frames carry consecutive sequences.
func (p ToolLoopParams) emitToolStartedOrdered(call tools.ToolCall) error {
	p.Sink.seqMu.Lock()
	defer p.Sink.seqMu.Unlock()
	return emitToolStarted(p.Sink, p.MessageID, call)
}

// logToolCompleted is the per-call receipt. p.Log already carries module and
// op_id. An absent tool call id is omitted, never replaced by a placeholder.
func (p ToolLoopParams) logToolCompleted(ctx context.Context, outcome ToolLoopOutcome, call tools.ToolCall, result tools.ToolResult, duration time.Duration, iteration int, retentionErr error, log *slog.Logger) {
	summary := tools.SummarizeToolCall(call.Name, call.Arguments)
	errorCode, cause := toolReceiptFailure(call.Name, result)
	decision := "completed"
	if result.IsError {
		decision = "failed"
	}
	var attrs []any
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
	diag.Receipt(log).InfoContext(ctx, "message: tool call completed", attrs...)
}
