package message

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// UnitKindToolCall is the canonical unit of one provider tool call in the
// tool loop: from tool.started to the retained tool.completed frame.
const UnitKindToolCall = "tool.call"

// callStop is what one call asks of the rest of its turn.
type callStop int

const (
	callContinue callStop = iota
	callEndedTurn
	callRepeatedFailure
)

// runToolCall runs one provider tool call as one "tool.call" unit. Its single
// event is written by the deferred End after the effect (the call ran, then
// tool.completed was or was not retained), so a failure or a panic still
// writes it. Registry.Run records its admission decisions and the call's typed
// cause on the same unit (tools.WithCallUnit) and writes no event of its own.
//
// The event replaces the "tool call completed" receipt, the oversize warning,
// the end-turn line and the repeated-failure line: each is a field or the
// cause on this one event.
func (p ToolLoopParams) runToolCall(ctx context.Context, call tools.ToolCall, iteration, remaining int,
	loop ToolLoopOutcome, failures *toolFailureRun, log *slog.Logger) (result tools.ToolResult, stop callStop, repeats int, err error) {
	ctx, unit := diag.StartUnit(ctx, p.UnitLog, diag.UnitSpec{Kind: UnitKindToolCall,
		Module: seam.ModuleMessage, OperationID: p.OperationID, TraceID: p.TraceID})
	defer unit.End(&err)
	unit.Set("tool", call.Name)
	if call.ID != "" {
		unit.Set("tool_call_id", call.ID)
	}
	unit.Set("iteration", iteration)
	if loop.UsageAttemptID != "" {
		unit.Set("usage_attempt_id", string(loop.UsageAttemptID))
	}
	if action := receiptAction(call.Name, tools.SummarizeToolCall(call.Name, call.Arguments).Action); action != "" {
		unit.Set("action", action)
	}

	started := time.Now()
	if err = emitToolStarted(p.Sink, p.MessageID, call); err != nil {
		unit.SetEffect(seam.EffectNone)
		unit.SetCause(loopCause("tool_started_retention", err))
		return result, callContinue, 0, fmt.Errorf("tool.started retention: %w", err)
	}

	callCtx := tools.WithCallUnit(ctx, call.ID)
	cancel := func() {}
	if p.CallTimeout > 0 && !p.Registry.IsOperatorWait(tools.WaitSubject(call)) && !toolOwnsExecutionDeadline(call.Name) {
		callCtx, cancel = context.WithTimeout(callCtx, p.CallTimeout)
	}
	// One completion point: the call's usage attempt, tool call id and the
	// admitted attempt's model and route become the Palace writer stamp.
	callCtx = tools.WithCallWriter(callCtx, tools.ExecutionContextFrom(callCtx), loop.UsageAttemptID, call.ID, loop.Model, loop.Route)
	stopRun := unit.Stage("run")
	result, runErr := p.runCallWithProgress(callCtx, call, iteration, log)
	stopRun()
	cancel()
	if runErr != nil {
		// Registry.Run's own contract never returns a non-nil error for a
		// registered handler's failure -- that becomes IsError:true instead. A
		// non-nil err here is a host-side fault Run could not turn into a
		// result; it still becomes a result, so a call is never dropped.
		result = tools.ToolResult{ToolCallID: call.ID, Content: runErr.Error(), IsError: true,
			Failure: &tools.Failure{Kind: tools.FailureHost, Cause: loopCause("registry_run_error", runErr)}}
	}
	result = withToolTiming(result, started, time.Since(started))
	tools.RecordCall(unit, call, result)

	result, completedEvent, oversize := prepareToolCompleted(p.Sink, p.MessageID, call, result)
	if oversize {
		// The tool ran; the model gets a named tool error instead of its result.
		unit.Set("result_oversize", true)
		unit.SetOutcome(seam.UnitOutcomePartial)
		unit.SetCause(tools.ScrubCause(seam.Cause{Source: "internal/message.RunToolLoop", Type: "result_oversize", Detail: result.Content}))
	}
	stopRetain := unit.Stage("retain")
	retentionErr := p.Sink.emitPrepared(completedEvent)
	stopRetain()
	unit.Set("tool_completed_retained", retentionErr == nil)
	if retentionErr != nil {
		// A sink failure cannot erase evidence that the tool ran: the effect the
		// tool reported stands, and the result is not called retained.
		unit.SetOutcome(seam.UnitOutcomePartial)
		_, effect, handlerCause := tools.CallOutcome(call, result)
		if effect == seam.EffectNone {
			unit.SetOutcome(seam.UnitOutcomeFailed)
		}
		// The handler's own cause is the first fault and stays the cause; the
		// retention failure rides beside it.
		retention := loopCause("tool_completed_retention", retentionErr)
		if handlerCause.IsZero() {
			unit.SetCause(retention)
		} else {
			unit.Set("retention_error_type", retention.Type)
			unit.Set("retention_error", retention.Detail)
		}
		return result, callContinue, 0, fmt.Errorf("tool.completed retention: %w", retentionErr)
	}

	if result.EndTurn && !result.IsError {
		unit.Set("ended_turn", true)
		unit.Count("skipped_calls", int64(remaining))
		return result, callEndedTurn, 0, nil
	}
	repeats, stopLoop := failures.observe(call, result)
	if stopLoop {
		unit.Set("loop_stopped", "identical_tool_failure_repeated")
		unit.Set("repeated_count", repeats)
		unit.Set("repeated_threshold", repeatedToolFailureLimit)
		unit.Count("skipped_calls", int64(remaining))
		return result, callRepeatedFailure, repeats, nil
	}
	return result, callContinue, 0, nil
}

// loopCause keeps a loop-side error typed: the wire contract's TypedError
// when one is in the chain, otherwise the Go error's type, text and chain,
// scrubbed of credential forms (tools.ScrubCause).
func loopCause(typ string, err error) seam.Cause {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return tools.ScrubCause(seam.CauseFromTypedError(typed))
	}
	c := seam.Cause{Source: "internal/message.RunToolLoop", Type: typ, Detail: err.Error()}
	for next := errors.Unwrap(err); next != nil && len(c.Chain) < 8; next = errors.Unwrap(next) {
		c.Chain = append(c.Chain, fmt.Sprintf("%T: %s", next, next.Error()))
	}
	return tools.ScrubCause(c)
}
