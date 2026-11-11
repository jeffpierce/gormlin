package browser

import (
	"context"
	"fmt"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Input receipts describe native issuance and the earlier target measurement.
// Neither a successful queue callback nor a matching readback proves delivery
// into that context; CEF input has no expected-context argument.
type actionResult struct {
	Action             string                   `json:"action"`
	Outcome            string                   `json:"outcome"`
	InputPath          string                   `json:"input_path,omitempty"`
	InputDelivery      string                   `json:"input_delivery"`
	TargetRect         *Rect                    `json:"target_rect,omitempty"`
	TargetContext      seam.BrowserReadContext  `json:"target_context"`
	TargetObservedAt   string                   `json:"target_observed_at"`
	MetadataSource     string                   `json:"metadata_source"`
	Hazard             string                   `json:"hazard,omitempty"`
	CursorDelta        *cursorDelta             `json:"cursor_delta,omitempty"`
	Readback           *string                  `json:"readback,omitempty"`
	ReadbackStatus     string                   `json:"readback_status,omitempty"`
	ReadbackErrorCode  string                   `json:"readback_error_code,omitempty"`
	ReadbackContext    *seam.BrowserReadContext `json:"readback_context,omitempty"`
	ReadbackObservedAt string                   `json:"readback_observed_at,omitempty"`
	ReadbackURL        string                   `json:"readback_url,omitempty"`
	ReadbackTitle      string                   `json:"readback_title,omitempty"`
	ReadbackTruncated  *bool                    `json:"readback_truncated,omitempty"`
	URL                string                   `json:"url,omitempty"`
	Title              string                   `json:"title,omitempty"`
	ElapsedMS          int64                    `json:"elapsed_ms"`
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
	// JOIN RECONCILIATION (w5b): the landed measurement script classifies
	// ARIA combobox widgets as a hazard beyond the trust contract's
	// covered/off-viewport/disabled set. A combobox is exactly how every
	// modern search box presents (observed live: DuckDuckGo's own search
	// field), and refusing it makes the wave's named capability impossible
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
	rect := target.Rect
	slog.InfoContext(ctx, "browser input issued", "module", FamilyModule, "action", "click_selector",
		"dispatch_id", dispatchID, "input_path", "host-injected", "cursor_delta", *delta,
		"input_delivery", "not_context_fenced", "target_context_id", target.Context.ContextID)
	result, err := tools.JSONResult(actionResult{
		Action: "click_selector", InputPath: "host-injected", TargetRect: &rect,
		CursorDelta: delta, URL: target.URL, Title: target.Title, ElapsedMS: time.Since(start).Milliseconds(),
		Outcome: "issued", InputDelivery: "not_context_fenced", TargetContext: target.Context,
		TargetObservedAt: target.ObservedAt, MetadataSource: "target_measurement",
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

	result := actionResult{
		Action: "type_into_selector", Outcome: "issued", InputPath: "host-injected",
		InputDelivery: "not_context_fenced", TargetRect: &target.Rect, TargetContext: target.Context,
		TargetObservedAt: target.ObservedAt, MetadataSource: "target_measurement",
		CursorDelta: delta, URL: target.URL, Title: target.Title,
	}
	f.readInputValue(ctx, target, selector, &result)
	result.ElapsedMS = time.Since(start).Milliseconds()
	// Counts only, never the text: the field holding as many characters as were
	// typed is how the log shows the keys landed. -1 is no readback.
	readbackChars := -1
	if result.Readback != nil {
		readbackChars = utf8.RuneCountInString(*result.Readback)
	}
	slog.InfoContext(ctx, "browser input issued", "module", FamilyModule, "action", "type_into_selector",
		"dispatch_id", dispatchID, "input_path", "host-injected", "cursor_delta", *delta, "submit", submit,
		"input_delivery", result.InputDelivery, "target_context_id", target.Context.ContextID,
		"readback_status", result.ReadbackStatus, "read_error_code", result.ReadbackErrorCode,
		"typed_chars", utf8.RuneCountInString(text), "readback_chars", readbackChars)
	encoded, err := tools.JSONResult(result)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser.type_into_selector"), encoded)
}

func (f *Family) screenshot(ctx context.Context, operationID, toolCallID string) (tools.ToolResult, error) {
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

	meta, jsonErr := tools.JSONResult(map[string]any{
		"action": "screenshot", "capture_path": captured.Metadata.Source, "uri": uri,
		"operation_id": operationID, "tool_call_id": toolCallID, "object": ref,
		"accepted_origin": execution.AcceptedOrigin, "standing_agent_id": execution.StandingAgentID,
		"config_revision": execution.ConfigRevision,
		"width":           captured.Width, "height": captured.Height, "capture": captured.Metadata,
		"context_association": "not_atomic", "untrusted_content": true,
		"elapsed_ms": time.Since(start).Milliseconds(),
	})
	if jsonErr != nil {
		return tools.ToolResult{}, jsonErr
	}

	slog.InfoContext(ctx, "browser action completed", "module", FamilyModule, "action", "screenshot",
		"receipt", true, "operation_id", operationID, "tool_call_id", toolCallID,
		"capture_path", captured.Metadata.Source, "uri", uri, "object", ref, "capture", captured.Metadata)
	result := meta
	result.Blocks = append(image.Blocks, meta.Blocks...)
	return frameToolResult(ctx, NewWebContentSecurity("browser.screenshot"), result)
}
