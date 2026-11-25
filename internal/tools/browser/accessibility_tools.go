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
	reader, ok := f.DOM.(auditReader)
	if !ok {
		return tools.ToolResult{}, newError(CodeUnknown, action, "bundled axe reader is unavailable", nil)
	}
	result, err := reader.ReadAxeAudit(ctx, nil)
	if err != nil {
		code := readErrorCode(err)
		slog.WarnContext(ctx, "browser axe audit failed", "module", FamilyModule, "effect", "the tool call returned an error to the agent", "action", action, "read_error_code", code)
		return tools.ToolResult{}, newError(CodeUnknown, action, "axe audit failed: "+code, err)
	}
	if !result.Context.Valid() || result.ObservedAt == "" || result.TabID == "" ||
		result.AxeVersion != dom.AxeVersion || result.Violations == nil || result.Incomplete == nil {
		slog.WarnContext(ctx, "browser axe audit lacks expected metadata", "module", FamilyModule,
			"effect", "the audit was returned to the agent anyway", "action", action,
			"context_valid", result.Context.Valid(), "observed_at_empty", result.ObservedAt == "",
			"tab_id_empty", result.TabID == "", "axe_version", result.AxeVersion)
	}
	payload := map[string]any{
		"action": action, "url": result.URL, "title": result.Title,
		"violations": result.Violations, "incomplete": result.Incomplete,
		"violation_count": result.ViolationCount, "incomplete_count": result.IncompleteCount,
		"truncated": result.Truncated, "finding_limit": 10, "node_limit_per_finding": 2,
	}
	if note := f.notePageRead(ctx, action, result.Context, result.URL); note != "" {
		payload["page_changed"] = note
	}
	logReadMetadata(ctx, action, "cef-renderer-bundled-axe", started, result.Context, result.ObservedAt, result.TabID,
		result.TargetID, result.Generation, result.Revision, result.StartRevision, result.DocumentRevision,
		"axe_version", result.AxeVersion, "read_consistency", "same_native_context_and_document_revision_before_after_async_audit")
	output, err := tools.JSONResult(payload)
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
	reader, ok := f.DOM.(contrastReader)
	if !ok {
		return tools.ToolResult{}, newError(CodeUnknown, action, "computed contrast reader is unavailable", nil)
	}
	result, err := reader.MeasureContrast(ctx, selector, nil)
	if err != nil {
		code := readErrorCode(err)
		slog.WarnContext(ctx, "browser contrast read failed", "module", FamilyModule, "effect", "the tool call returned an error to the agent", "action", action, "read_error_code", code)
		return tools.ToolResult{}, newError(CodeUnknown, action, "contrast read failed: "+code, err)
	}
	if !result.Context.Valid() || result.ObservedAt == "" || result.TabID == "" {
		slog.WarnContext(ctx, "browser contrast read lacks expected metadata", "module", FamilyModule,
			"effect", "the measurement was returned to the agent anyway", "action", action,
			"context_valid", result.Context.Valid(), "observed_at_empty", result.ObservedAt == "", "tab_id_empty", result.TabID == "")
	}
	payload := map[string]any{
		"action": action, "selector": result.Selector, "status": result.Status, "reason": result.Reason,
		"observed_foreground": result.Foreground, "observed_background": result.Background,
		"background_source": result.BackgroundSource, "ratio": result.Ratio,
		"url": result.URL, "title": result.Title,
	}
	if note := f.notePageRead(ctx, action, result.Context, result.URL); note != "" {
		payload["page_changed"] = note
	}
	logReadMetadata(ctx, action, "cef-renderer-computed-style", started, result.Context, result.ObservedAt, result.TabID,
		result.TargetID, result.Generation, result.Revision, result.StartRevision, result.DocumentRevision,
		"read_consistency", "single_native_context_evaluation_document_revision_checked")
	output, err := tools.JSONResult(payload)
	if err != nil {
		return tools.ToolResult{}, err
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), output)
}
