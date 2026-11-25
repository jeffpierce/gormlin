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
	reader, ok := f.DOM.(qualifiedAccessibility)
	if !ok {
		return tools.ToolResult{}, newError(CodeUnknown, action, "computed accessibility reader is unavailable", nil)
	}
	result, err := reader.ReadAccessibility(ctx, nil)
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
		slog.WarnContext(ctx, "browser accessibility read lacks native context metadata", "module", FamilyModule,
			"effect", "the read was returned to the agent anyway", "action", action,
			"context_valid", result.Context.Valid(), "observed_at_empty", result.ObservedAt == "",
			"nodes_nil", result.Nodes == nil, "tab_id_empty", result.TabID == "")
	}
	payload := map[string]any{
		"action": action, "nodes": result.Nodes, "url": result.URL, "title": result.Title,
		"truncated": result.Truncated, "truncated_by": result.TruncatedBy,
		"source_node_count": result.NodeCount, "node_limit": result.NodeLimit,
	}
	if result.ClippedTextNodes > 0 {
		payload["clipped_text_nodes"] = result.ClippedTextNodes
		payload["node_text_limit_chars"] = dom.AccessibilityNodeTextLimit
	}
	if note := f.notePageRead(ctx, action, result.Context, result.URL); note != "" {
		payload["page_changed"] = note
	}
	logReadMetadata(ctx, action, "cef-devtools-accessibility", started, result.Context, result.ObservedAt, result.TabID,
		result.TargetID, result.Generation, result.Revision, result.StartRevision, result.DocumentRevision,
		"nodes", len(result.Nodes), "truncated", result.Truncated, "node_bytes", result.NodeBytes,
		"node_byte_budget", result.NodeByteBudget, "clipped_text_nodes", result.ClippedTextNodes,
		"read_consistency", "same_native_context_and_observed_document_revision_before_after_async_tree")
	output, err := tools.JSONResult(payload)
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
