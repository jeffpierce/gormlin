package main

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

const axPageMetadata = `(function(){return JSON.stringify({url:String(location.href),title:String(document.title)});})()`

type axPage struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

// ExtractAccessibility brackets CEF's platform accessibility result with two
// native main-frame V8-context reads and a host-owned document revision, then
// parses the whole tree for a snapshot (no node cap). This rejects a replaced
// tab/document; the tree and DOM metadata are still sampled sequentially.
func (d cefDOM) ExtractAccessibility(ctx context.Context) (string, dom.AccessibilityExtraction, error) {
	scope, err := d.currentAuditScope()
	if err != nil {
		return "", dom.AccessibilityExtraction{}, err
	}
	if binding, ok := browserTargetFromContext(ctx); ok && binding.handle != scope.handle {
		return "", dom.AccessibilityExtraction{}, &dom.NativeReadError{Code: "stale_context"}
	}
	readCtx, cancel := context.WithTimeout(ctx, browsertools.AccessibilityReadBudget)
	defer cancel()
	readCtx = withBrowserTarget(readCtx, browserTargetBinding{handle: scope.handle,
		targetID: scope.targetID, generation: scope.generation})
	beforeRaw, beforeContext, err := d.hostAdapter.nativeRead(readCtx, nil, axPageMetadata)
	if err != nil {
		return "", dom.AccessibilityExtraction{}, &browsertools.ReadStageError{Stage: "page_metadata", Err: err}
	}
	var before axPage
	if json.Unmarshal([]byte(beforeRaw), &before) != nil || before.URL == "" {
		return "", dom.AccessibilityExtraction{}, &dom.NativeReadError{Code: "result_type"}
	}
	if !d.auditScopeUnchanged(scope) {
		return "", dom.AccessibilityExtraction{}, &dom.NativeReadError{Code: "stale_context"}
	}
	treeRaw, requestID, nativeSource, err := d.hostAdapter.host.ReadAXTree(readCtx, scope.handle)
	if err != nil {
		return "", dom.AccessibilityExtraction{}, &browsertools.ReadStageError{Stage: "computed_tree", Err: err}
	}
	afterRaw, afterContext, err := d.hostAdapter.nativeRead(readCtx, &beforeContext, axPageMetadata)
	if err != nil {
		return "", dom.AccessibilityExtraction{}, &browsertools.ReadStageError{Stage: "page_metadata_after", Err: err}
	}
	var after axPage
	if json.Unmarshal([]byte(afterRaw), &after) != nil || after.URL == "" {
		return "", dom.AccessibilityExtraction{}, &dom.NativeReadError{Code: "result_type"}
	}
	settledScope, err := d.currentAuditScope()
	if err != nil {
		return "", dom.AccessibilityExtraction{}, &dom.NativeReadError{Code: "stale_context"}
	}
	if afterContext != beforeContext || after.URL != before.URL ||
		settledScope.handle != scope.handle || settledScope.tabID != scope.tabID ||
		settledScope.targetID != scope.targetID || settledScope.generation != scope.generation ||
		settledScope.documentRevision != scope.documentRevision {
		return "", dom.AccessibilityExtraction{}, &dom.NativeReadError{Code: "stale_context"}
	}
	result, err := dom.ParseAccessibilityFull(ctx, treeRaw, beforeContext, before.URL, after.Title, "")
	if err != nil {
		return "", dom.AccessibilityExtraction{}, err
	}
	result.Source = nativeSource.Source
	result.IgnoredNodesAvailable = nativeSource.IgnoredNodesAvailable
	result.IgnoredNodesCause = nativeSource.IgnoredNodesCause
	result.UnavailableRoles = nativeSource.UnavailableRoles
	provenance := tools.ExecutionContextFrom(ctx)
	// DEBUG: the call's one INFO is the tool's "browser read served".
	slog.DebugContext(ctx, "browser accessibility tree observed", "module", "browser", "receipt", true,
		"operation_id", provenance.OperationID, "tool_call_id", provenance.ToolCallID,
		"request_id", requestID, "handle", scope.handle,
		"tab_id", scope.tabID, "target_id", scope.targetID,
		"generation", scope.generation, "start_revision", scope.revision,
		"revision", settledScope.revision, "document_revision", scope.documentRevision,
		"browser_id", beforeContext.BrowserID, "frame_id", beforeContext.FrameID,
		"renderer_id", beforeContext.RendererID, "context_id", beforeContext.ContextID,
		"source_nodes", result.NodeCount, "content_bytes", result.ContentBytes, "tree_bytes", len(treeRaw))
	return visibleSnapshotOwner(scope.handle), result, nil
}
