package browser

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// mutatingAction reports whether action needs browser input ownership. Reads
// and screenshots observe without taking the wheel.
func mutatingAction(action string) bool {
	switch action {
	case "read_page", "read_accessibility_tree", "audit_accessibility", "measure_contrast", "screenshot", "list_tabs":
		return false
	default:
		return true
	}
}

// actionDispatchAttrs returns the validated scalar arguments the dispatch
// receipt may carry. Typed text, selector text, URL text, and page content
// never appear: a selector or URL contributes only its byte length.
func actionDispatchAttrs(action string, params map[string]any) []any {
	attrs := []any{"mutation", mutatingAction(action)}
	if _, sent := params["expected_context"]; sent {
		// The agent no longer has this parameter; an old habit is ignored, not refused.
		attrs = append(attrs, "expected_context_ignored", true)
	}
	switch action {
	case "scroll":
		if direction, amount, err := scrollArguments(params); err == nil {
			attrs = append(attrs, "direction", direction, "amount", amount)
		}
	case "click_selector", "measure_contrast":
		attrs = append(attrs, "selector_len", len(stringParam(params, "selector")))
	case "type_into_selector":
		attrs = append(attrs, "selector_len", len(stringParam(params, "selector")), "submit", optionalBool(params, "submit"))
	case "read_page":
		if format := stringParam(params, "format"); format == "text" || format == "elements" {
			attrs = append(attrs, "format", format)
		}
	case "evaluate":
		attrs = append(attrs, "script_len", len(stringParam(params, "script")))
	case "select_option":
		attrs = append(attrs, "selector_len", len(stringParam(params, "selector")), "match_mode", stringParam(params, "match_mode"))
	case "switch_tab", "close_tab":
		attrs = append(attrs, "tab_id", stringParam(params, "tab_id"))
	case "handle_dialog":
		attrs = append(attrs, "dialog_action", stringParam(params, "dialog_action"), "text_len", len(stringParam(params, "text")))
	case "navigate", "new_tab":
		attrs = append(attrs, "url_len", len(stringParam(params, "url")))
	}
	return attrs
}

// logActionDispatch is the durable receipt that an admitted browser action is
// about to run, written for read-only actions as well as mutations.
func logActionDispatch(ctx context.Context, action string, params map[string]any) {
	execution := tools.ExecutionContextFrom(ctx)
	attrs := []any{"module", FamilyModule, "receipt", true, "family", FamilyName, "action", action,
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID,
		"config_revision", execution.ConfigRevision}
	slog.InfoContext(ctx, "browser action dispatch", append(attrs, actionDispatchAttrs(action, params)...)...)
}

// withInputDispatch names one native input action for the receipt the CEF
// host writes immediately before the native unit (diag.InputDispatchingMessage).
// The host adds the native handle, target generation, and preflight readback.
func withInputDispatch(ctx context.Context, action string, attrs ...slog.Attr) (context.Context, string) {
	execution := tools.ExecutionContextFrom(ctx)
	id := string(seam.NewOpaqueID())
	base := []slog.Attr{
		slog.String("operation_id", string(execution.OperationID)),
		slog.String("tool_call_id", execution.ToolCallID),
	}
	return diag.WithDispatch(ctx, diag.Dispatch{ID: id, Action: action, Attrs: append(base, attrs...)}), id
}

// targetRectAttrs describes a measured target by geometry only.
func targetRectAttrs(target Target) []slog.Attr {
	return []slog.Attr{
		slog.Float64("target_x", target.Rect.X), slog.Float64("target_y", target.Rect.Y),
		slog.Float64("target_width", target.Rect.Width), slog.Float64("target_height", target.Rect.Height),
		slog.Int64("target_browser_id", target.Context.BrowserID),
	}
}

func optionalBool(params map[string]any, key string) bool {
	value, _ := params[key].(bool)
	return value
}
