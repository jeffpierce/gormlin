package browser

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// QualifiedDOM preserves the native execution coordinate and metadata from the
// same evaluation. ReadTargetValue must qualify against target.Context.
type QualifiedDOM interface {
	ReadPage(ctx context.Context, format string, expected *seam.BrowserReadContext) (dom.PageRead, error)
	ReadTargetValue(ctx context.Context, target Target, selector string) (TargetReadback, error)
}

// ReadHostSnapshot is a second host observation taken after the DOM read. It
// cannot be atomically associated with that document or its navigation.
type ReadHostSnapshot struct {
	TargetID             string                  `json:"target_id"`
	ControllerGeneration uint64                  `json:"controller_generation"`
	ObservedAt           time.Time               `json:"observed_at"`
	BrowserObservation   seam.BrowserObservation `json:"browser_observation"`
	Ownership            seam.BrowserOwnership   `json:"ownership"`
	Presentation         *ReadPresentation       `json:"presentation,omitempty"`
	DOMAssociation       string                  `json:"dom_association"`
	Consistency          string                  `json:"consistency"`
}

type TargetReadback struct {
	Context       seam.BrowserReadContext `json:"execution_context"`
	URL           string                  `json:"url"`
	Title         string                  `json:"title"`
	Value         string                  `json:"value"`
	ValueWithheld string                  `json:"value_withheld,omitempty"`
	ObservedAt    string                  `json:"observed_at"`
	Truncated     bool                    `json:"truncated"`
}

func (f *Family) readPage(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	start := time.Now()
	execution := tools.ExecutionContextFrom(ctx)
	format := stringParam(params, "format")
	if format == "" {
		format = "text"
	}
	if format != "text" && format != "elements" {
		return tools.ToolResult{}, newError(CodeUnknown, "read_page", "unsupported page format", nil)
	}
	offset, err := readOffsetParam(params, format)
	if err != nil {
		slog.WarnContext(ctx, "browser page read refused", "module", FamilyModule, "effect", "the tool call returned an error to the agent", "action", "read_page",
			"operation_id", string(execution.OperationID), "tool_call_id", execution.ToolCallID, "format", format, "cause", err)
		return tools.ToolResult{}, newError(CodeUnknown, "read_page", err.Error(), err)
	}
	expected, err := expectedReadContext(params)
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, "read_page", err.Error(), err)
	}
	qualified, ok := f.DOM.(QualifiedDOM)
	if !ok {
		return tools.ToolResult{}, newError(CodeUnknown, "read_page", "qualified page reader is unavailable", nil)
	}
	page, err := qualified.ReadPage(dom.WithTextOffset(ctx, offset), format, expected)
	if err != nil {
		code := readErrorCode(err)
		slog.WarnContext(ctx, "browser page read failed", "module", FamilyModule, "effect", "the tool call returned an error to the agent", "action", "read_page",
			"operation_id", string(execution.OperationID), "tool_call_id", execution.ToolCallID,
			"config_revision", execution.ConfigRevision.String(), "read_error_code", code)
		return tools.ToolResult{}, newError(CodeUnknown, "read_page", "page read failed: "+code, err)
	}
	if !page.Context.Valid() || page.ObservedAt == "" {
		return tools.ToolResult{}, newError(CodeUnknown, "read_page", "qualified page reader returned invalid provenance", nil)
	}
	if expected != nil && page.Context != *expected {
		return tools.ToolResult{}, newError(CodeUnknown, "read_page", "qualified page reader returned a mismatched context", nil)
	}
	var hostSnapshot *ReadHostSnapshot
	if f.ReadHostSnapshot != nil {
		observed := f.ReadHostSnapshot()
		hostSnapshot = &observed
	}
	var content any = page.Text
	contentScope := "readable_text"
	if format == "elements" {
		content = page.Elements
		contentScope = "semantic_elements_and_readable_text"
	}
	resultPayload := map[string]any{
		"action": "read_page", "input_path": "dom-bridge", "format": format, "content": content,
		"content_scope": contentScope, "readable_text": page.Text,
		"url": page.URL, "title": page.Title, "execution_context": page.Context,
		"document_ready_state": page.DocumentReadyState,
		"observed_at":          page.ObservedAt, "truncated": page.Truncated,
		"truncation_reasons": append([]string{}, page.TruncationReasons...), "limits": page.Limits,
		"read_consistency": "single_context_evaluation", "elapsed_ms": time.Since(start).Milliseconds(),
		"form_values": page.FormValues,
	}
	if format == "text" {
		// offset/next_offset/total_chars are UTF-16 character positions in the
		// readable text; next_offset is absent on the last page, total_chars
		// whenever the walk hit a limit before the end of the text.
		resultPayload["offset"] = page.TextOffset
		if page.NextOffset != nil {
			resultPayload["next_offset"] = *page.NextOffset
		}
		if page.TotalChars != nil {
			resultPayload["total_chars"] = *page.TotalChars
		}
	}
	if page.Viewport != nil {
		resultPayload["viewport"] = page.Viewport
	}
	if hostSnapshot != nil {
		resultPayload["host_snapshot"] = hostSnapshot
	}
	result, err := tools.JSONResult(resultPayload)
	if err != nil {
		return tools.ToolResult{}, err
	}
	slog.InfoContext(ctx, "browser page read observed", "module", FamilyModule, "action", "read_page",
		"operation_id", string(execution.OperationID), "tool_call_id", execution.ToolCallID,
		"config_revision", execution.ConfigRevision.String(),
		"format", format, "browser_id", page.Context.BrowserID, "frame_id", page.Context.FrameID,
		"content_scope", contentScope, "readable_text_chars", len(page.Text), "offset", page.TextOffset, "more_remains", page.NextOffset != nil,
		"next_offset", intPtrLog(page.NextOffset), "total_chars", intPtrLog(page.TotalChars), "viewport", page.Viewport,
		"renderer_id", page.Context.RendererID, "context_id", page.Context.ContextID,
		"document_ready_state", page.DocumentReadyState,
		"truncated", page.Truncated, "truncation_reasons", page.TruncationReasons,
		"visited_nodes", page.Limits.VisitedNodes, "returned_elements", page.Limits.ReturnedElements,
		"root_candidate_scan_limited", page.Limits.RootCandidateScanLimited,
		"form_values_read", page.FormValues.Read, "form_values_withheld", page.FormValues.Withheld,
		"form_values_withheld_reasons", page.FormValues.WithheldReasons)
	if hostSnapshot != nil {
		slog.InfoContext(ctx, "browser page read host snapshot", "module", FamilyModule, "action", "read_page",
			"operation_id", string(execution.OperationID), "tool_call_id", execution.ToolCallID,
			"config_revision", execution.ConfigRevision.String(),
			"target_id", hostSnapshot.TargetID, "controller_generation", hostSnapshot.ControllerGeneration,
			"host_observed_at", hostSnapshot.ObservedAt, "browser_observation_revision", hostSnapshot.BrowserObservation.Revision,
			"document_revision", hostSnapshot.BrowserObservation.DocumentRevision,
			"loading", hostSnapshot.BrowserObservation.Loading, "ownership_revision", hostSnapshot.Ownership.Revision,
			"owner_state", hostSnapshot.Ownership.State, "dom_association", hostSnapshot.DOMAssociation)
	}
	return frameToolResult(ctx, NewWebContentSecurity("browser.read_page"), result)
}

func (f *Family) readInputValue(ctx context.Context, target Target, selector string, result *actionResult) {
	result.Readback = nil
	result.ReadbackWithheldReason = ""
	result.ReadbackErrorCode = ""
	result.ReadbackContext = nil
	result.ReadbackObservedAt = ""
	result.ReadbackURL, result.ReadbackTitle = "", ""
	result.ReadbackTruncated = nil
	qualified, ok := f.DOM.(QualifiedDOM)
	if !ok {
		result.ReadbackStatus, result.ReadbackErrorCode = "unavailable", "unavailable"
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	readback, err := qualified.ReadTargetValue(readCtx, target, selector)
	if err != nil {
		result.ReadbackStatus, result.ReadbackErrorCode = "failed", readErrorCode(err)
	} else if !readback.Context.Valid() || readback.Context != target.Context || readback.ObservedAt == "" {
		result.ReadbackStatus, result.ReadbackErrorCode = "failed", "invalid_context_reply"
	} else {
		result.ReadbackContext = &readback.Context
		result.ReadbackObservedAt = readback.ObservedAt
		result.ReadbackURL, result.ReadbackTitle = readback.URL, readback.Title
		if readback.ValueWithheld != "" {
			// Treat withholding as a separate observation, even if a malformed
			// adapter also supplied a value. Never let that value reach JSONResult.
			readback.Value = ""
			readback.Truncated = false
			result.ReadbackStatus = "withheld"
			result.ReadbackWithheldReason = dom.NormalizeTargetValueWithheldReason(readback.ValueWithheld)
		} else {
			result.ReadbackStatus = "observed"
			result.Readback = &readback.Value
			result.ReadbackTruncated = &readback.Truncated
		}
	}
	slog.InfoContext(ctx, "browser input readback observed", "module", FamilyModule,
		"readback_status", result.ReadbackStatus, "read_error_code", result.ReadbackErrorCode,
		"readback_withheld_reason", result.ReadbackWithheldReason,
		"context_id", target.Context.ContextID, "renderer_id", target.Context.RendererID)
}

func readErrorCode(err error) string {
	var coded interface{ ReadErrorCode() string }
	if errors.As(err, &coded) {
		return coded.ReadErrorCode()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	return "read_failed"
}
