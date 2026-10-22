package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type qualifiedAccessibility interface {
	ReadAccessibility(context.Context, *seam.BrowserReadContext) (dom.AccessibilityRead, error)
}

func (f *Family) readAccessibilityTree(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	const action = "read_accessibility_tree"
	started := time.Now()
	expected, err := expectedReadContext(params)
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, err.Error(), err)
	}
	reader, ok := f.DOM.(qualifiedAccessibility)
	if !ok {
		return tools.ToolResult{}, newError(CodeUnknown, action, "computed accessibility reader is unavailable", nil)
	}
	result, err := reader.ReadAccessibility(ctx, expected)
	if err != nil {
		code := readErrorCode(err)
		observed, limit := readErrorSize(err)
		// The shape cause is structural (JSON offset, field, type), never page
		// text; other causes may carry evaluator output and stay out.
		cause := dom.AccessibilityShapeCause(err)
		provenance := tools.ExecutionContextFrom(ctx)
		slog.WarnContext(ctx, "browser accessibility read failed", "module", FamilyModule,
			"action", action, "read_error_code", code, "error", cause, "operation_id", provenance.OperationID,
			"tool_call_id", provenance.ToolCallID, "observed_bytes", observed, "limit_bytes", limit,
			"elapsed_ms", time.Since(started).Milliseconds())
		message := "accessibility tree read failed: " + code
		switch {
		case code == "result_too_large" && observed > 0 && limit > 0:
			message = fmt.Sprintf("accessibility tree read failed: result_too_large (this page's computed tree is %.1f MB, over the %d MB read limit); use read_page or a screenshot for this page",
				float64(observed)/(1024*1024), limit/(1024*1024))
		case cause != "":
			message += " (" + cause + ")"
		}
		return tools.ToolResult{}, newError(CodeUnknown, action, message, err)
	}
	if !result.Context.Valid() || result.ObservedAt == "" || result.Nodes == nil || result.TabID == "" {
		return tools.ToolResult{}, newError(CodeUnknown, action, "computed accessibility reader returned invalid provenance", nil)
	}
	if expected != nil && result.Context != *expected {
		return tools.ToolResult{}, newError(CodeUnknown, action, "computed accessibility reader returned a mismatched context", nil)
	}
	output, err := tools.JSONResult(map[string]any{
		"action": action, "input_path": "cef-devtools-accessibility",
		"scope": "main_frame", "nodes": result.Nodes,
		"url": result.URL, "title": result.Title,
		"execution_context": result.Context, "observed_at": result.ObservedAt,
		"tab_id": result.TabID, "target_id": result.TargetID,
		"generation": result.Generation, "revision": result.Revision,
		"start_revision": result.StartRevision, "document_revision": result.DocumentRevision,
		"truncated": result.Truncated, "truncated_by": result.TruncatedBy,
		"source_node_count": result.NodeCount, "node_limit": result.NodeLimit,
		"clipped_text_nodes": result.ClippedTextNodes, "node_text_limit_chars": dom.AccessibilityNodeTextLimit,
		"node_bytes": result.NodeBytes, "node_byte_budget": result.NodeByteBudget,
		"read_consistency": "same_native_context_and_observed_document_revision_before_after_async_tree",
		"elapsed_ms":       time.Since(started).Milliseconds(),
	})
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), output)
}

// readErrorSize names the refused size and the cap it exceeded when the native
// read reports one (cef.ReadError), so the refusal says how far over it was.
func readErrorSize(err error) (observed, limit int) {
	var sized interface{ ReadSize() (int, int) }
	if errors.As(err, &sized) {
		return sized.ReadSize()
	}
	return 0, 0
}
