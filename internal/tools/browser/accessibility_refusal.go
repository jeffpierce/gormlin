package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// CodeAXUnavailable refuses a fresh read_accessibility_tree that failed for a
// reason other than the tree's size or time: Chromium's computed tree was not
// read on this tab. The message carries the native read code and cause.
const CodeAXUnavailable = "ERR-BROWSER-AX-UNAVAILABLE"

// axTabChanged are the native read codes that mean the tab moved, closed or
// was saturated under the read, not that the accessibility bridge broke.
var axTabChanged = map[string]bool{"stale_context": true, "agent_detached": true, "closed": true,
	"renderer_gone": true, "busy": true}

// axReadRefusal is the decision for a fresh read_accessibility_tree that failed
// and was neither over size, over time nor cancelled. A tab that changed under
// the read is WARN; anything else is a broken bridge, ERROR with its real
// cause. Both name a next step that can work; neither is a cursor problem.
func axReadRefusal(ctx context.Context, kind, code string, err error) *Error {
	execution := tools.ExecutionContextFrom(ctx)
	cause := readErrorCause(err)
	if cause == "" {
		cause = dom.AccessibilityShapeCause(err)
	}
	stage := readStage(err)
	attrs := []any{"module", FamilyModule, "action", accessibilityKind, "kind", kind, "code", "ax_unavailable",
		"read_stage", stage, "read_error_code", code, "cause", cause,
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID}
	detail := fmt.Sprintf("read_error_code=%s, stage=%s", code, stage)
	if cause != "" {
		detail += ", cause=" + cause
	}
	if axTabChanged[code] {
		slog.WarnContext(ctx, "browser read refused: the tab changed under the accessibility tree read", attrs...)
		return newError(CodeAXUnavailable, accessibilityKind, "ax_unavailable: the tab navigated, closed or was busy "+
			"while Chromium's computed accessibility tree was read ("+detail+"); read the tree again once the tab "+
			"settles, or use read_page (format text or elements)", err)
	}
	slog.ErrorContext(ctx, "browser read failed: native accessibility tree bridge", attrs...)
	return newError(CodeAXUnavailable, accessibilityKind, "ax_unavailable: Chromium's computed accessibility tree "+
		"could not be read on this tab ("+detail+"); use read_page (format text or elements, optionally with a "+
		"selector) for this page instead", err)
}

// readErrorCause is the native cause a cef.ReadError carries, when it has one.
func readErrorCause(err error) string {
	var caused interface{ ReadCause() string }
	if errors.As(err, &caused) {
		return caused.ReadCause()
	}
	return ""
}
