package message

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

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
	loop ToolLoopOutcome, failures *toolFailureRun, log *slog.Logger, startedRetained bool) (result tools.ToolResult, stop callStop, repeats int, err error) {
	ctx, unit := p.startToolCallUnit(ctx, call, iteration, loop)
	defer unit.End(&err)

	started := time.Now()
	if !startedRetained {
		if err = p.emitToolStartedOrdered(call); err != nil {
			unit.SetEffect(seam.EffectNone)
			unit.SetCause(loopCause("tool_started_retention", err))
			return result, callContinue, 0, fmt.Errorf("tool.started retention: %w", err)
		}
	}
	unit.Set("tool_started_retained", true)

	callCtx := tools.WithCallUnit(ctx, call.ID)
	cancel := func() {}
	if p.CallTimeout > 0 && !p.Registry.IsOperatorWait(tools.WaitSubject(call)) && !toolOwnsExecutionDeadline(call.Name) {
		callCtx, cancel = context.WithTimeout(callCtx, p.CallTimeout)
	}
	// One completion point: the call's usage attempt, tool call id and the
	// admitted attempt's model and route become the Palace writer stamp.
	callCtx = tools.WithCallWriter(callCtx, tools.ExecutionContextFrom(callCtx), loop.UsageAttemptID, call.ID, loop.Model, loop.Route)
	stopRun := unit.Stage("run")
	var runErr error
	func() {
		defer func() {
			if panicked := recover(); panicked != nil {
				cause := safeToolErrorCause(fmt.Sprint(panicked))
				result = tools.ToolResult{ToolCallID: call.ID, IsError: true,
					Content: fmt.Sprintf("The %s tool call panicked and was stopped: %s", safeToolLabel(call.Name), cause),
					Failure: &tools.Failure{Kind: tools.FailureHost, Cause: loopCause("tool_handler_panic", errors.New(cause))}}
				diag.Receipt(log).ErrorContext(ctx, "message: tool call panicked",
					"decision_point", "tool_round", "decision", "panic_as_error_result",
					"tool", safeToolLabel(call.Name), "tool_call_id", call.ID, "cause", cause, "iteration", iteration)
			}
		}()
		result, runErr = p.runCallWithProgress(callCtx, call, iteration, log)
	}()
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
	if p.HostShutdownStarted != nil && p.HostShutdownStarted() && result.Failure != nil && result.Failure.Kind == tools.FailureCancelled {
		_, _, originalCause := tools.CallOutcome(call, result)
		if originalCause.Source != "" {
			unit.Set("cancellation_cause_source", originalCause.Source)
		}
		if originalCause.Type != "" {
			unit.Set("cancellation_cause_type", originalCause.Type)
		}
		if originalCause.Detail != "" {
			unit.Set("cancellation_cause_detail", originalCause.Detail)
		}
		unit.SetCause(seam.Cause{Code: seam.CodeCancelled, Source: "internal/message",
			Type: seam.HostShutdownCauseType, Detail: originalCause.Detail})
	}

	stopRetain := unit.Stage("retain")
	result, oversize, retentionErr := p.retainToolCompleted(call, result)
	stopRetain()
	if oversize {
		// The tool ran; the model gets a named tool error instead of its result.
		unit.Set("result_oversize", true)
		unit.SetOutcome(seam.UnitOutcomePartial)
		unit.SetCause(tools.ScrubCause(seam.Cause{Source: "internal/message.RunToolLoop", Type: "result_oversize", Detail: result.Content}))
	}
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

func (p ToolLoopParams) startToolCallUnit(ctx context.Context, call tools.ToolCall, iteration int, loop ToolLoopOutcome) (context.Context, *diag.Unit) {
	ctx, unit := diag.StartUnit(ctx, p.UnitLog, diag.UnitSpec{Kind: UnitKindToolCall,
		Module: seam.ModuleMessage, OperationID: p.OperationID, TraceID: p.TraceID})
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
	return ctx, unit
}

// recordToolStartedRetentionFailure preserves the attempted call's typed
// evidence even when the parallel batch stops before launching any handlers.
func (p ToolLoopParams) recordToolStartedRetentionFailure(ctx context.Context, call tools.ToolCall, iteration int, loop ToolLoopOutcome, cause error) {
	_, unit := p.startToolCallUnit(ctx, call, iteration, loop)
	unit.SetOutcome(seam.UnitOutcomeFailed)
	unit.SetEffect(seam.EffectNone)
	err := fmt.Errorf("tool.started retention: %w", cause)
	unit.SetCause(loopCause("tool_started_retention", cause))
	unit.End(&err)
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

// safeToolErrorCause keeps the panic result bounded and operator-safe.
func safeToolErrorCause(value string) string {
	value = strings.TrimSpace(strings.SplitN(value, "\n", 2)[0])
	if value == "" || utf8.RuneCountInString(value) > 512 {
		return "tool failed; detailed cause omitted"
	}
	value, _ = diag.RedactOperatorSummary(value)
	runes := []rune(value)
	if len(runes) > 180 {
		value = string(runes[:179]) + "…"
	}
	return value
}
