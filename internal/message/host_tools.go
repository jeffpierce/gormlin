package message

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palace"
)

// hostToolsControl freezes the registry's advertised definitions for one
// accepted dispatch and binds execution to that dispatch's context. The
// adapter owns protocol admission and stream events; this callback owns only
// the registry effect and its canonical result conversion.
func hostToolsControl(dispatchCtx context.Context, registry *tools.Registry, log *slog.Logger, admit func(context.Context) bool, waitForOperator func(string) bool, definitions []seam.ToolDefinition, usageAttemptID, traceID seam.OpaqueID) *seam.HostToolControl {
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
		Execute: func(adapterCtx context.Context, call seam.ToolCall) (seam.ToolResult, error) {
			return executeHostTool(dispatchCtx, adapterCtx, call, hostToolRun{registry: registry, log: log,
				admit: admit, allowedName: allowedName, usageAttemptID: usageAttemptID, traceID: traceID})
		},
	}
}

// hostToolContext retains the accepted dispatch values while making either
// the adapter request cancellation or the accepted operation cancellation
// cancel the context observed by the registry handler.
func hostToolContext(dispatchCtx, adapterCtx context.Context) (context.Context, context.CancelFunc) {
	merged, cancel := context.WithCancelCause(dispatchCtx)
	forwardAdapterStop := func() {
		cause := context.Cause(adapterCtx)
		if cause == nil {
			cause = adapterCtx.Err()
		}
		cancel(cause)
	}
	// An already-ended adapter must be visible even before AfterFunc runs.
	if adapterCtx.Err() != nil {
		forwardAdapterStop()
	}
	stopAdapter := context.AfterFunc(adapterCtx, forwardAdapterStop)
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
