package browser

import (
	"context"
	"fmt"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// actionResult is what the agent sees of a click or type: that the input was
// issued, the value read back from the field, and the page it landed on. How
// the input was delivered, the measured target and the cursor movement go to
// the "browser input issued" log line. Neither a successful queue callback nor
// a matching readback proves delivery into that page; CEF input has no
// expected-context argument.
type actionResult struct {
	Action                 string  `json:"action"`
	Outcome                string  `json:"outcome"`
	Readback               *string `json:"readback,omitempty"`
	ReadbackStatus         string  `json:"readback_status,omitempty"`
	ReadbackErrorCode      string  `json:"readback_error_code,omitempty"`
	ReadbackWithheldReason string  `json:"readback_withheld_reason,omitempty"`
	ReadbackTruncated      *bool   `json:"readback_truncated,omitempty"`
	URL                    string  `json:"url,omitempty"`
	Title                  string  `json:"title,omitempty"`
}

// resolveOrRefuse measures selector's target and enforces G1: a hazard found
// by DOM.ResolveTarget refuses the action with a typed ERR-BROWSER-TARGET; it
// never triggers a DOM-side dispatch as a fallback.
func (f *Family) resolveOrRefuse(ctx context.Context, action, selector string) (Target, error) {
	target, err := f.DOM.ResolveTarget(ctx, selector)
	if err != nil {
		return Target{}, newError(CodeTarget, action, fmt.Sprintf("selector %q could not be resolved", selector), err)
	}
	if !target.Context.Valid() || target.ObservedAt == "" {
		return Target{}, newError(CodeTarget, action, "qualified target measurement is unavailable", nil)
	}
	// JOIN RECONCILIATION: the landed measurement script classifies
	// ARIA combobox widgets as a hazard beyond the trust contract's
	// covered/off-viewport/disabled set. A combobox is exactly how every
	// modern search box presents (observed live: DuckDuckGo's own search
	// field), and refusing it makes the named capability impossible
	// by construction. It is a legitimate host-injected TEXT TARGET, so it
	// proceeds with an informational receipt; the native-select hazard
	// (genuinely un-typeable) and every G1 class still refuse.
	if target.Hazard == "combobox" {
		slog.InfoContext(ctx, "browser combobox target allowed", "module", FamilyModule,
			"action", action, "selector", selector, "reason", target.Reason)
		target.Hazard = ""
		target.Reason = ""
		return target, nil
	}
	if target.Hazard != "" {
		slog.InfoContext(ctx, "browser target refused", "module", FamilyModule, "receipt", true, "action", action,
			"selector", selector, "hazard", target.Hazard, "reason", target.Reason)
		return Target{}, newTargetError(action, target)
	}
	return target, nil
}

func (f *Family) navigate(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	url, err := requireString(params, "url")
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "navigate", err.Error(), nil)
	}
	return f.navigation(ctx, "navigate", url)
}

func (f *Family) clickSelector(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	start := time.Now()
	selector, err := requireString(params, "selector")
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "click_selector", err.Error(), nil)
	}
	target, refuseErr := f.resolveOrRefuse(ctx, "click_selector", selector)
	if refuseErr != nil {
		return tools.ToolResult{}, refuseErr
	}
	cx, cy := target.Rect.Center()
	inputCtx, dispatchID := withInputDispatch(ctx, "click_selector", append(targetRectAttrs(target),
		slog.Int("selector_len", len(selector)))...)
	delta, measured, injectErr := measureCursorDelta(func() error {
		if err := f.Host.MouseMove(inputCtx, cx, cy); err != nil {
			return err
		}
		return f.Host.MouseClick(inputCtx, cx, cy)
	})
	if !measured {
		slog.DebugContext(ctx, "browser cursor measurement failed", "module", FamilyModule, "effect", "no visual cursor was drawn; the action itself proceeded", "action", "click_selector")
	}
	if injectErr != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "click_selector", "host-injected click failed", injectErr)
	}
	slog.InfoContext(ctx, "browser input issued", "module", FamilyModule, "action", "click_selector",
		"dispatch_id", dispatchID, "input_path", "host-injected", "cursor_delta", *delta,
		"input_delivery", "not_context_fenced", "target_context_id", target.Context.ContextID,
		"target_observed_at", target.ObservedAt, "metadata_source", "target_measurement",
		"target_rect", target.Rect, "elapsed_ms", time.Since(start).Milliseconds())
	result, err := tools.JSONResult(actionResult{
		Action: "click_selector", Outcome: "issued", URL: target.URL, Title: target.Title,
	})
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser.click_selector"), result)
}

func (f *Family) typeIntoSelector(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	start := time.Now()
	selector, err := requireString(params, "selector")
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "type_into_selector", err.Error(), nil)
	}
	text, err := requireString(params, "text")
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "type_into_selector", err.Error(), nil)
	}
	submit := optionalBool(params, "submit")

	target, refuseErr := f.resolveOrRefuse(ctx, "type_into_selector", selector)
	if refuseErr != nil {
		return tools.ToolResult{}, refuseErr
	}
	cx, cy := target.Rect.Center()
	// Only the focus click carries the dispatch receipt: per-key units stay
	// debug-module records with no flush barrier, and typed text is never logged.
	clickCtx, dispatchID := withInputDispatch(ctx, "type_into_selector", append(targetRectAttrs(target),
		slog.Int("selector_len", len(selector)), slog.Bool("submit", submit))...)

	delta, measured, injectErr := measureCursorDelta(func() error {
		// Click to focus, then key events per rune; Enter last when submit.
		if err := f.Host.MouseMove(ctx, cx, cy); err != nil {
			return err
		}
		if err := f.Host.MouseClick(clickCtx, cx, cy); err != nil {
			return err
		}
		for _, r := range text {
			if err := f.Host.Key(ctx, KeyEvent{Character: r}); err != nil {
				return fmt.Errorf("key event failed: %w", err)
			}
		}
		if submit {
			return f.Host.Key(ctx, KeyEvent{IsEnter: true})
		}
		return nil
	})
	if !measured {
		slog.DebugContext(ctx, "browser cursor measurement failed", "module", FamilyModule, "effect", "no visual cursor was drawn; the action itself proceeded", "action", "type_into_selector")
	}
	if injectErr != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "type_into_selector", "host-injected type failed", injectErr)
	}

	result := actionResult{Action: "type_into_selector", Outcome: "issued", URL: target.URL, Title: target.Title}
	f.readInputValue(ctx, target, selector, &result)
	slog.InfoContext(ctx, "browser input issued", "module", FamilyModule, "action", "type_into_selector",
		"dispatch_id", dispatchID, "input_path", "host-injected", "cursor_delta", *delta, "submit", submit,
		"input_delivery", "not_context_fenced", "target_context_id", target.Context.ContextID,
		"target_observed_at", target.ObservedAt, "metadata_source", "target_measurement",
		"target_rect", target.Rect, "elapsed_ms", time.Since(start).Milliseconds(),
		"readback_status", result.ReadbackStatus, "read_error_code", result.ReadbackErrorCode,
		"readback_withheld_reason", result.ReadbackWithheldReason, "typed_chars", utf8.RuneCountInString(text))
	encoded, err := tools.JSONResult(result)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser.type_into_selector"), encoded)
}

func (f *Family) screenshot(ctx context.Context, operationID, toolCallID string, privateAccessCheck func() error) (tools.ToolResult, error) {
	start := time.Now()
	captured, err := f.Host.Capture(ctx)
	if err != nil {
		slog.WarnContext(ctx, "browser capture failed", "module", FamilyModule, "receipt", true,
			"effect", "no screenshot was returned to the agent",
			"operation_id", operationID, "tool_call_id", toolCallID, "cause", err)
		return tools.ToolResult{}, newError(CodeCapture, "screenshot", "browser capture failed: "+err.Error(), err)
	}
	if f.Objects == nil {
		return tools.ToolResult{}, newError(CodeCapture, "screenshot", "object store is unavailable", nil)
	}
	jpegBytes, err := screenshotJPEG(captured.PNG)
	if err != nil {
		return tools.ToolResult{}, newError(CodeCapture, "screenshot", "screenshot JPEG encoding failed", err)
	}
	if privateAccessCheck != nil {
		if err := privateAccessCheck(); err != nil {
			return tools.ToolResult{}, err
		}
	}
	ref, err := f.Objects.Put(ctx, jpegBytes, "image/jpeg")
	if err != nil {
		return tools.ToolResult{}, newError(CodeCapture, "screenshot", "immutable object publication failed", err)
	}
	uri := f.Objects.URI(ref)
	image := tools.ImageResult(jpegBytes, "image/jpeg")
	image.Blocks[0].URI = uri
	image.Blocks[0].Filename = toolCallID + ".jpg"
	// Canonical consumers resolve the verified object; no inline image bytes
	// enter stream frames, logs, or transcript storage.
	image.Blocks[0].Data = nil
	execution := tools.ExecutionContextFrom(ctx)

	// Origin, object digest, capture path and timing are in the log line below.
	meta, jsonErr := tools.JSONResult(map[string]any{
		"action": "screenshot", "uri": uri, "width": captured.Width, "height": captured.Height,
	})
	if jsonErr != nil {
		return tools.ToolResult{}, jsonErr
	}

	audit := []any{"module", FamilyModule, "action", "screenshot",
		"receipt", true, "operation_id", operationID, "tool_call_id", toolCallID,
		"capture_path", captured.Metadata.Source, "capture", captured.Metadata,
		"accepted_origin", execution.AcceptedOrigin, "standing_agent_id", execution.StandingAgentID,
		"config_revision", execution.ConfigRevision, "elapsed_ms", time.Since(start).Milliseconds()}
	if privateAccessCheck == nil {
		audit = append(audit, "uri", uri, "object", ref)
	}
	slog.InfoContext(ctx, "browser action completed", audit...)
	result := meta
	result.Blocks = append(image.Blocks, meta.Blocks...)
	return frameToolResult(ctx, NewWebContentSecurity("browser.screenshot"), result)
}
