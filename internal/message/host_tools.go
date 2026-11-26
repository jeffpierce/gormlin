package message

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolprogress"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palace"
)

// hostToolsControl freezes the registry's advertised definitions for one
// accepted dispatch and binds execution to that dispatch's context. The
// adapter owns protocol admission and stream events; this callback owns only
// the registry effect and its canonical result conversion.
func hostToolsControl(dispatchCtx context.Context, registry *tools.Registry, log *slog.Logger, admit func(context.Context) bool, waitForOperator func(string) bool, definitions []seam.ToolDefinition, usageAttemptID seam.OpaqueID) *seam.HostToolControl {
	if registry == nil {
		return nil
	}
	if dispatchCtx == nil {
		dispatchCtx = context.Background()
	}
	if log == nil {
		log = slog.Default()
	}

	allowed := make(map[string]struct{}, len(definitions))
	for _, definition := range definitions {
		allowed[definition.Name] = struct{}{}
	}

	allowedName := func(ctx context.Context, name string) bool {
		if _, ok := allowed[name]; ok {
			return true
		}
		// A grant can appear while this provider turn is open. Use the same
		// model-facing names as a fresh Prime tool catalog.
		return tools.HasGrantedPrimaryAuthority(ctx) && slices.ContainsFunc(palace.ModelFacingDefinitions(registry.Definitions()),
			func(def tools.ToolDefinition) bool { return def.Name == name })
	}

	// subject is "tool" or "tool.action": a family action can wait on the
	// operator (dag.task_hold) while its sibling actions never do.
	acceptedOperatorWait := func(subject string) bool {
		name, _, _ := strings.Cut(subject, ".")
		return waitForOperator != nil && allowedName(dispatchCtx, name) && waitForOperator(subject)
	}
	return &seam.HostToolControl{
		Definitions:     definitions,
		WaitForOperator: acceptedOperatorWait,
		Execute: func(adapterCtx context.Context, call seam.ToolCall) (result seam.ToolResult, err error) {
			started := time.Now()
			defer func() {
				if recovered := recover(); recovered != nil {
					result = hostToolError(call.ID, "host tool execution failed", elapsedPointer(started))
					result.StampTiming(started, time.Since(started))
					err = nil
					log.Error("message: host tool handler panicked", "receipt", true, "cause", "handler_panic",
						"effect", "the model receives a host tool error for this call",
						"decision_point", "host_tool_completion",
						"call_id", string(call.ID), "tool", call.Name,
						"duration_ms", *result.DurationMS, "started_at", result.StartedAt, "is_error", true)
					return
				}
				// Every return path ends here: the saved row gets this call's own
				// start and finish, not the turn's accepted time.
				result.StampTiming(started, time.Since(started))
				log.Info("message: host tool completed", "receipt", true,
					"decision_point", "host_tool_completion",
					"call_id", string(call.ID), "tool", call.Name,
					"duration_ms", *result.DurationMS, "started_at", result.StartedAt, "is_error", result.IsError)
			}()

			if adapterCtx == nil {
				adapterCtx = context.Background()
			}
			callCtx, stop := hostToolContext(dispatchCtx, adapterCtx)
			defer stop()
			if err := dispatchCtx.Err(); err != nil {
				return hostToolError(call.ID, "host tool call cancelled", elapsedPointer(started)), nil
			}
			if err := adapterCtx.Err(); err != nil {
				return hostToolError(call.ID, "host tool call cancelled", elapsedPointer(started)), nil
			}
			if !allowedName(callCtx, call.Name) {
				log.Warn("message: host tool rejected", "effect", "the model's call to a tool outside this turn's allowed set was answered with an error",
					"decision_point", "host_tool_rejection",
					"call_id", string(call.ID), "tool", call.Name)
				return hostToolError(call.ID, "host tool call rejected", elapsedPointer(started)), nil
			}

			if err := dispatchCtx.Err(); err != nil {
				return hostToolError(call.ID, "host tool call cancelled", elapsedPointer(started)), nil
			}
			if err := adapterCtx.Err(); err != nil {
				return hostToolError(call.ID, "host tool call cancelled", elapsedPointer(started)), nil
			}
			if err := callCtx.Err(); err != nil {
				return hostToolError(call.ID, "host tool call cancelled", elapsedPointer(started)), nil
			}

			// Model and route ride the dispatch context (usage.go set them from
			// the admitted attempt); WithCallWriter completes the writer stamp.
			callCtx = tools.WithCallWriter(toolprogress.Forward(callCtx, adapterCtx), tools.ExecutionContextFrom(dispatchCtx), usageAttemptID, string(call.ID), "", "")
			toolCall := tools.ToolCall{
				ID:        string(call.ID),
				IDSource:  call.IDSource,
				Name:      call.Name,
				Arguments: append(json.RawMessage(nil), call.Arguments...),
				Index:     call.Index,
			}
			// This is the linearization point shared with Authority.Cancel.
			// Cancellation after admission cancels an already in-flight effect.
			if admit == nil || !admit(callCtx) {
				return hostToolError(call.ID, "host tool call cancelled before admission", elapsedPointer(started)), nil
			}
			log.Info("message: host tool admitted", "receipt", true, "call_id", string(call.ID), "tool", call.Name)
			registeredResult, runErr := registry.Run(callCtx, toolCall)
			if runErr != nil {
				return hostToolError(call.ID, "host tool execution failed", elapsedPointer(started)), nil
			}
			canonicalResult := canonicalRegistryResult(registeredResult)
			canonicalResult.ToolCallID, canonicalResult.DurationMS = call.ID, elapsedPointer(started)
			return canonicalResult, nil
		},
	}
}

// hostToolContext retains the accepted dispatch values while making either
// the adapter request cancellation or the accepted operation cancellation
// cancel the context observed by the registry handler.
func hostToolContext(dispatchCtx, adapterCtx context.Context) (context.Context, context.CancelFunc) {
	merged, cancel := context.WithCancelCause(dispatchCtx)
	stopAdapter := context.AfterFunc(adapterCtx, func() {
		cause := context.Cause(adapterCtx)
		if cause == nil {
			cause = adapterCtx.Err()
		}
		cancel(cause)
	})
	return merged, func() {
		stopAdapter()
		cancel(context.Canceled)
	}
}

func hostToolError(callID seam.OpaqueID, message string, duration *int64) seam.ToolResult {
	return seam.ToolResult{
		ToolCallID: callID,
		Content: seam.Content{Blocks: []seam.ContentBlock{{
			Type: seam.ContentBlockText,
			Text: message,
		}}},
		IsError:    true,
		DurationMS: duration,
	}
}

func elapsedPointer(started time.Time) *int64 {
	elapsed := time.Since(started).Milliseconds()
	return &elapsed
}
