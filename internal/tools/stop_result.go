package tools

import (
	"context"
	"encoding/json"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stopResultKey struct{}
type stopResultProjection struct{ project func(error) ToolResult }
type stopResultSlot struct {
	current atomic.Pointer[stopResultProjection]
}

// SetStopResult installs host-owned, immediate cancellation evidence for a
// handler whose started effects can outlive Stop. The projection must not wait
// or invoke any effect. Install/publish before entering the possible effect.
// The same projection preserves delivery evidence if a handler panics or its
// completion fence fails. All other handlers keep existing behavior.
func SetStopResult(ctx context.Context, project func(error) ToolResult) {
	if slot, _ := ctx.Value(stopResultKey{}).(*stopResultSlot); slot != nil {
		slot.current.Store(&stopResultProjection{project: project})
	}
}

func projectedStopResult(ctx context.Context, cause error) (ToolResult, bool) {
	if slot, _ := ctx.Value(stopResultKey{}).(*stopResultSlot); slot != nil {
		if current := slot.current.Load(); current != nil && current.project != nil {
			return current.project(cause), true
		}
	}
	return ToolResult{}, false
}

func runWithStopResult(ctx context.Context, call ToolCall, run func(context.Context) (ToolResult, error)) (ToolResult, error) {
	ctx = context.WithValue(ctx, stopResultKey{}, &stopResultSlot{})
	return runUntilStopped(ctx, call, func() (ToolResult, error) { return run(ctx) })
}

// A completion-fence failure can withhold the result body, but cannot erase
// same-invocation delivery evidence or imply rollback. Preserve only the
// qualified host facts, not the page body. Other families are unchanged.
func interruptedToolResult(ctx context.Context, callID string, result ToolResult, cause error) (out ToolResult) {
	defer func() { out = bindToolResultIdentity(out, callID) }()
	if result.Canonical != nil {
		var meta map[string]any
		if json.Unmarshal(result.Canonical.Metadata, &meta) == nil && meta["source"] == "webmcp" && meta["tool_call_id"] == callID {
			const note = "Host completion failed. The page result is withheld; this does not undo the call's effects."
			facts := map[string]any{"completion_error": true, "is_error": true}
			for _, key := range []string{"source", "tool_call_id", "call_id", "delivery", "effect_uncertain", "settlement_observed", "outcome", "code", "cause"} {
				if value, ok := meta[key]; ok {
					facts[key] = value
				}
			}
			metadata, _ := json.Marshal(facts)
			text := "webmcp host delivery evidence (host-authored): " + string(metadata) + "\n" + note
			canonical := seam.ToolResult{ToolCallID: result.Canonical.ToolCallID, DurationMS: result.Canonical.DurationMS,
				Content: seam.TextContent(text), Metadata: metadata, IsError: true}
			result.Canonical, result.IsError = &canonical, true
			result.Content = text
			result.Blocks = []Block{{Type: BlockTypeText, Text: text}}
			return result
		}
	}
	if projected, ok := projectedStopResult(ctx, cause); ok {
		return projected
	}
	return errorToolResultFromError(callID, cause)
}

// completionFenceResult is the result of a call whose completion fence failed
// or panicked after its handler: the handler's result is withheld
// (interruptedToolResult), and the unit event is a host fault with an unknown
// effect, never a completed call (completionFailure). A handler panic already
// recorded is the first fault and is kept.
func completionFenceResult(ctx context.Context, callID string, result ToolResult, cause error) ToolResult {
	prior := result.Failure
	result = interruptedToolResult(ctx, callID, result, cause)
	result.Failure = completionFailure(cause, prior)
	return result
}

// Replacement paths can run after (or skip) normal handler normalization.
// Bind both envelopes from the supplied invocation, never embedded page data.
func bindToolResultIdentity(result ToolResult, callID string) ToolResult {
	result.ToolCallID = callID
	if result.Canonical != nil {
		canonical := *result.Canonical
		canonical.ToolCallID, canonical.IsError = seam.OpaqueID(callID), result.IsError
		result.Canonical = &canonical
	}
	return result
}
