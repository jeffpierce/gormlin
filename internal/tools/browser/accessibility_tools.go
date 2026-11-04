package browser

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type auditReader interface {
	ReadAxeAudit(context.Context, *seam.BrowserReadContext) (dom.AxeAuditRead, error)
}

type contrastReader interface {
	MeasureContrast(context.Context, string, *seam.BrowserReadContext) (dom.ContrastRead, error)
}

func (f *Family) auditAccessibility(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	const action = "audit_accessibility"
	started := time.Now()
	expected, err := expectedReadContext(params)
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, err.Error(), err)
	}
	reader, ok := f.DOM.(auditReader)
	if !ok {
		return tools.ToolResult{}, newError(CodeUnknown, action, "bundled axe reader is unavailable", nil)
	}
	result, err := reader.ReadAxeAudit(ctx, expected)
	if err != nil {
		code := readErrorCode(err)
		slog.WarnContext(ctx, "browser axe audit failed", "module", FamilyModule, "effect", "the tool call returned an error to the agent", "action", action, "read_error_code", code)
		return tools.ToolResult{}, newError(CodeUnknown, action, "axe audit failed: "+code, err)
	}
	if !result.Context.Valid() || result.ObservedAt == "" || result.TabID == "" ||
		result.AxeVersion != dom.AxeVersion || result.Violations == nil || result.Incomplete == nil ||
		(expected != nil && result.Context != *expected) {
		return tools.ToolResult{}, newError(CodeUnknown, action, "axe audit returned invalid provenance", nil)
	}
	output, err := tools.JSONResult(map[string]any{
		"action": action, "input_path": "cef-renderer-bundled-axe", "scope": "main_frame",
		"axe_version": result.AxeVersion, "url": result.URL, "title": result.Title,
		"violations": result.Violations, "incomplete": result.Incomplete,
		"violation_count": result.ViolationCount, "incomplete_count": result.IncompleteCount,
		"truncated": result.Truncated, "finding_limit": 10, "node_limit_per_finding": 2,
		"execution_context": result.Context, "observed_at": result.ObservedAt,
		"tab_id": result.TabID, "target_id": result.TargetID, "generation": result.Generation,
		"revision": result.Revision, "document_revision": result.DocumentRevision,
		"start_revision":   result.StartRevision,
		"read_consistency": "same_native_context_and_document_revision_before_after_async_audit",
		"elapsed_ms":       time.Since(started).Milliseconds(),
	})
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), output)
}

func (f *Family) measureContrast(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	const action = "measure_contrast"
	started := time.Now()
	selector, err := requireString(params, "selector")
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, err.Error(), err)
	}
	expected, err := expectedReadContext(params)
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, err.Error(), err)
	}
	reader, ok := f.DOM.(contrastReader)
	if !ok {
		return tools.ToolResult{}, newError(CodeUnknown, action, "computed contrast reader is unavailable", nil)
	}
	result, err := reader.MeasureContrast(ctx, selector, expected)
	if err != nil {
		code := readErrorCode(err)
		slog.WarnContext(ctx, "browser contrast read failed", "module", FamilyModule, "effect", "the tool call returned an error to the agent", "action", action, "read_error_code", code)
		return tools.ToolResult{}, newError(CodeUnknown, action, "contrast read failed: "+code, err)
	}
	if !result.Context.Valid() || result.ObservedAt == "" || result.TabID == "" ||
		(expected != nil && result.Context != *expected) {
		return tools.ToolResult{}, newError(CodeUnknown, action, "contrast read returned invalid provenance", nil)
	}
	output, err := tools.JSONResult(map[string]any{
		"action": action, "input_path": "cef-renderer-computed-style", "scope": "main_frame",
		"selector": result.Selector, "status": result.Status, "reason": result.Reason,
		"observed_foreground": result.Foreground, "observed_background": result.Background,
		"background_source": result.BackgroundSource, "ratio": result.Ratio,
		"url": result.URL, "title": result.Title, "execution_context": result.Context,
		"observed_at": result.ObservedAt, "tab_id": result.TabID, "target_id": result.TargetID,
		"generation": result.Generation, "revision": result.Revision,
		"start_revision":    result.StartRevision,
		"document_revision": result.DocumentRevision,
		"read_consistency":  "single_native_context_evaluation_document_revision_checked",
		"elapsed_ms":        time.Since(started).Milliseconds(),
	})
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), output)
}
