package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const axPageMetadata = `(function(){return JSON.stringify({url:String(location.href),title:String(document.title)});})()`

type axPage struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

// ReadAccessibility brackets CEF's asynchronous computed-tree result with
// two native main-frame V8-context reads and a host-owned document revision.
// This rejects a replaced tab/document; the tree and DOM metadata are still
// sampled sequentially, not atomically.
func (d cefDOM) ReadAccessibility(ctx context.Context, expected *seam.BrowserReadContext) (dom.AccessibilityRead, error) {
	scope, err := d.currentAuditScope()
	if err != nil {
		return dom.AccessibilityRead{}, err
	}
	if binding, ok := browserTargetFromContext(ctx); ok && binding.handle != scope.handle {
		return dom.AccessibilityRead{}, &dom.NativeReadError{Code: "stale_context"}
	}
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	readCtx = withBrowserTarget(readCtx, browserTargetBinding{handle: scope.handle,
		targetID: scope.targetID, generation: scope.generation})
	beforeRaw, beforeContext, err := d.hostAdapter.nativeRead(readCtx, expected, axPageMetadata)
	if err != nil {
		return dom.AccessibilityRead{}, err
	}
	var before axPage
	if json.Unmarshal([]byte(beforeRaw), &before) != nil || before.URL == "" {
		return dom.AccessibilityRead{}, &dom.NativeReadError{Code: "result_type"}
	}
	if !d.auditScopeUnchanged(scope) {
		return dom.AccessibilityRead{}, &dom.NativeReadError{Code: "stale_context"}
	}
	treeRaw, requestID, err := d.hostAdapter.host.ReadAXTree(readCtx, scope.handle)
	if err != nil {
		return dom.AccessibilityRead{}, err
	}
	afterRaw, afterContext, err := d.hostAdapter.nativeRead(readCtx, &beforeContext, axPageMetadata)
	if err != nil {
		return dom.AccessibilityRead{}, err
	}
	var after axPage
	if json.Unmarshal([]byte(afterRaw), &after) != nil || after.URL == "" {
		return dom.AccessibilityRead{}, &dom.NativeReadError{Code: "result_type"}
	}
	settledScope, err := d.currentAuditScope()
	if err != nil {
		return dom.AccessibilityRead{}, &dom.NativeReadError{Code: "stale_context"}
	}
	if afterContext != beforeContext || after.URL != before.URL ||
		settledScope.handle != scope.handle || settledScope.tabID != scope.tabID ||
		settledScope.targetID != scope.targetID || settledScope.generation != scope.generation ||
		settledScope.documentRevision != scope.documentRevision {
		return dom.AccessibilityRead{}, &dom.NativeReadError{Code: "stale_context"}
	}
	result, err := dom.ParseAccessibilityRead(treeRaw, beforeContext, before.URL, after.Title)
	if err != nil {
		return dom.AccessibilityRead{}, err
	}
	result.TabID, result.TargetID = scope.tabID, scope.targetID
	result.Generation, result.DocumentRevision = scope.generation, scope.documentRevision
	result.StartRevision, result.Revision = scope.revision, settledScope.revision
	provenance := tools.ExecutionContextFrom(ctx)
	slog.InfoContext(ctx, "browser accessibility tree observed", "module", "browser", "receipt", true,
		"operation_id", provenance.OperationID, "tool_call_id", provenance.ToolCallID,
		"request_id", requestID, "handle", scope.handle,
		"tab_id", scope.tabID, "target_id", scope.targetID,
		"generation", scope.generation, "start_revision", scope.revision,
		"revision", settledScope.revision, "document_revision", scope.documentRevision,
		"browser_id", beforeContext.BrowserID, "frame_id", beforeContext.FrameID,
		"renderer_id", beforeContext.RendererID, "context_id", beforeContext.ContextID,
		"source_nodes", result.NodeCount, "returned_nodes", len(result.Nodes),
		"truncated", result.Truncated, "truncated_by", result.TruncatedBy,
		"clipped_text_nodes", result.ClippedTextNodes, "node_bytes", result.NodeBytes,
		"node_byte_budget", result.NodeByteBudget, "tree_bytes", len(treeRaw))
	return result, nil
}
