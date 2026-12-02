package message

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolprogress"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// UnitKindHostToolCall is the unit a native host tool call ends in: the
// provider's adapter asked for the call, and this side owns it from the first
// check to the result handed back, so a call stopped or rejected before the
// registry is on the same event as one the registry ran.
const UnitKindHostToolCall = "host_tool.call"

const hostToolSource = "internal/message.hostTools"

type hostToolRun struct {
	registry       *tools.Registry
	log            *slog.Logger
	admit          func(context.Context) bool
	allowedName    func(context.Context, string) bool
	usageAttemptID seam.OpaqueID
	// traceID is the accepted operation's trace, so the call's event joins it.
	traceID seam.OpaqueID
}

// executeHostTool runs one native host tool call and writes its one unit
// event. Every path, a Stop before admission and a rejected name included,
// records onto that event (tools.RecordCall); Registry.Run records onto it too
// (tools.WithCallUnit) and starts no unit of its own.
func executeHostTool(dispatchCtx, adapterCtx context.Context, call seam.ToolCall, h hostToolRun) (result seam.ToolResult, err error) {
	started := time.Now()
	toolCall := tools.ToolCall{ID: string(call.ID), IDSource: call.IDSource, Name: call.Name,
		Arguments: append(json.RawMessage(nil), call.Arguments...), Index: call.Index}
	if adapterCtx == nil {
		adapterCtx = context.Background()
	}
	mergedCtx, stop := hostToolContext(dispatchCtx, adapterCtx)
	defer stop()
	callCtx, unit := diag.StartUnit(mergedCtx, h.log, diag.UnitSpec{Kind: UnitKindHostToolCall,
		Module: seam.ModuleTools, OperationID: tools.ExecutionContextFrom(dispatchCtx).OperationID, TraceID: h.traceID})
	defer unit.End(nil)
	stopped := func(typ, message string) (seam.ToolResult, error) {
		cause := seam.Cause{Code: seam.CodeCancelled, Source: hostToolSource, Type: typ}
		// AfterFunc may not have forwarded the cancellation yet. We already
		// refused admission on adapterCtx.Err, so keep that context's cause.
		if dispatchCtx.Err() == nil && adapterCtx.Err() != nil {
			if request, ok := seam.RequestedCancelOf(adapterCtx); ok {
				unit.NoteCancelRequest(request)
			} else if ended := context.Cause(adapterCtx); ended != nil {
				cause.Detail = "adapter context: " + ended.Error()
			}
		}
		tools.RecordCall(unit, toolCall, tools.ToolResult{ToolCallID: toolCall.ID, IsError: true,
			Failure: &tools.Failure{Kind: tools.FailureCancelled, Effect: seam.EffectNone,
				Cause: cause}})
		return hostToolError(call.ID, message, elapsedPointer(started)), nil
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			result = hostToolError(call.ID, "host tool execution failed", elapsedPointer(started))
			err = nil
			tools.RecordCall(unit, toolCall, tools.ToolResult{ToolCallID: toolCall.ID, IsError: true,
				Failure: &tools.Failure{Kind: tools.FailureHost, Effect: seam.EffectUnknown,
					Cause: seam.Cause{Source: hostToolSource, Type: "host_tool_panic"}}})
		}
		// Every return path ends here: the saved row gets this call's own
		// start and finish, not the turn's accepted time.
		result.StampTiming(started, time.Since(started))
	}()

	if dispatchCtx.Err() != nil || adapterCtx.Err() != nil {
		return stopped("cancelled_before_admission", "host tool call cancelled")
	}
	if !h.allowedName(callCtx, call.Name) {
		// The model called a tool outside this turn's allowed set: a routine
		// refusal it reads and works around.
		tools.RecordCall(unit, toolCall, tools.ToolResult{ToolCallID: toolCall.ID, IsError: true,
			Failure: &tools.Failure{Kind: tools.FailureRefused, Cause: seam.Cause{Source: hostToolSource,
				Type: "tool_not_allowed_this_turn"}}})
		return hostToolError(call.ID, "host tool call rejected", elapsedPointer(started)), nil
	}
	if dispatchCtx.Err() != nil || adapterCtx.Err() != nil || callCtx.Err() != nil {
		return stopped("cancelled_before_admission", "host tool call cancelled")
	}

	// Model and route ride the dispatch context (usage.go set them from the
	// admitted attempt); WithCallWriter completes the writer stamp.
	callCtx = tools.WithCallWriter(toolprogress.Forward(callCtx, adapterCtx), tools.ExecutionContextFrom(dispatchCtx), h.usageAttemptID, string(call.ID), "", "")
	// This is the linearization point shared with Authority.Cancel.
	// Cancellation after admission cancels an already in-flight effect.
	if h.admit == nil || !h.admit(callCtx) {
		return stopped("cancelled_at_admission", "host tool call cancelled before admission")
	}
	stopRun := unit.Stage("run")
	registeredResult, runErr := h.registry.Run(tools.WithCallUnit(withWaitSubject(callCtx, toolCall), toolCall.ID), toolCall)
	stopRun()
	if runErr != nil {
		tools.RecordCall(unit, toolCall, tools.ToolResult{ToolCallID: toolCall.ID, IsError: true,
			Failure: &tools.Failure{Kind: tools.FailureHost, Cause: loopCause("registry_run_error", runErr)}})
		return hostToolError(call.ID, "host tool execution failed", elapsedPointer(started)), nil
	}
	tools.RecordCall(unit, toolCall, registeredResult)
	canonicalResult := canonicalRegistryResult(registeredResult)
	canonicalResult.ToolCallID, canonicalResult.DurationMS = call.ID, elapsedPointer(started)
	return canonicalResult, nil
}
