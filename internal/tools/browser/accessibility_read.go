package browser

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// SnapshotAccessibilityDOM reads the browser's whole platform accessibility
// tree once for a snapshot, naming the tab it read (the same owner as SnapshotDOM).
type SnapshotAccessibilityDOM interface {
	SnapshotOwner(ctx context.Context) (string, error)
	ExtractAccessibility(ctx context.Context) (string, dom.AccessibilityExtraction, error)
}

const accessibilityKind = "read_accessibility_tree"

// readAccessibilityTree serves the tree from the snapshot store, as readPage
// serves page text: no cursor reads the whole tree once, a cursor pages it.
func (f *Family) readAccessibilityTree(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	const action = accessibilityKind
	started := time.Now()
	args, err := parseSnapshotArgs(params, "", true)
	if err != nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, err.Error(), err)
	}
	if args.selector != "" {
		// The native platform reader returns the whole tree only; refuse before
		// reading it rather than after.
		refusal := &dom.ExtractError{Code: dom.ExtractSelectorUnsupported, Kind: "accessibility", Stage: "request"}
		slog.InfoContext(ctx, "browser read refused", "module", FamilyModule, "action", action, "code", refusal.Code,
			"operation_id", tools.ExecutionContextFrom(ctx).OperationID, "tool_call_id", tools.ExecutionContextFrom(ctx).ToolCallID)
		return tools.ToolResult{}, newError(CodeSelectorUnsupported, action, refusal.Error()+"; read without a selector, or use read_page with the selector", refusal)
	}
	reader, ok := f.DOM.(SnapshotAccessibilityDOM)
	if !ok {
		return tools.ToolResult{}, newError(CodeUnknown, action, "platform accessibility reader is unavailable", nil)
	}
	store := f.snapshotStore()
	if args.cursor != "" {
		owner, err := reader.SnapshotOwner(ctx)
		if err != nil {
			return tools.ToolResult{}, snapshotReadError(ctx, action, accessibilityKind, "owner", err)
		}
		page, err := store.Page(readsnap.PageRequest{Owner: owner, Kind: accessibilityKind, Cursor: args.cursor, Limit: args.limit})
		if err != nil {
			return tools.ToolResult{}, snapshotReadError(ctx, action, accessibilityKind, "cursor", err)
		}
		if err := f.refuseSnapshot(ctx, action, page.Meta.URL, page.Meta.Run); err != nil {
			return tools.ToolResult{}, err
		}
		logPageServed(ctx, action, owner, page, false, started)
		return f.pageResult(ctx, pagePayload(action, "", "nodes", page, false))
	}
	var (
		owner   string
		tree    dom.AccessibilityExtraction
		page    readsnap.Page
		rereads int
	)
	for {
		epoch := store.Epoch() // before the read: see readPage
		owner, tree, err = reader.ExtractAccessibility(ctx)
		if err != nil {
			return tools.ToolResult{}, snapshotReadError(ctx, action, accessibilityKind, "extract", err)
		}
		if err := f.refuseFileDocument(ctx, action, "walked_document", tree.URL); err != nil {
			return tools.ToolResult{}, err
		}
		items, err := encodeItems(tree.Nodes)
		if err != nil {
			return tools.ToolResult{}, snapshotReadError(ctx, action, accessibilityKind, "encode", err)
		}
		page, err = store.PutItems(readsnap.PutRequest{Owner: owner, Kind: accessibilityKind, FromEnd: args.fromEnd,
			Limit: args.limit, Epoch: epoch, Meta: readsnap.Meta{URL: tree.URL, Run: snapshotRun(ctx), Title: tree.Title,
				Source: tree.Source, IgnoredNodesAvailable: tree.IgnoredNodesAvailable, IgnoredNodesCause: tree.IgnoredNodesCause,
				UnavailableRoles: tree.UnavailableRoles,
				Walk:             readsnap.WalkStats{VisitedNodes: tree.NodeCount, WalkMs: tree.ParseMS}}}, items)
		if err == nil {
			break
		}
		again, refusal := rereadAfterInvalidation(ctx, action, accessibilityKind, owner, err, &rereads)
		if refusal != nil {
			return tools.ToolResult{}, refusal
		}
		if !again {
			return tools.ToolResult{}, snapshotReadError(ctx, action, accessibilityKind, "store", err)
		}
	}
	payload := pagePayload(action, "", "nodes", page, true)
	payload["source_node_count"] = tree.NodeCount
	if note := f.notePageRead(ctx, action, tree.Context, tree.URL); note != "" {
		payload["page_changed"] = note
	}
	logPageServed(ctx, action, owner, page, true, started, "browser_id", tree.Context.BrowserID,
		"context_id", tree.Context.ContextID, "raw_bytes", tree.RawBytes, "content_bytes", tree.ContentBytes,
		"rereads", rereads)
	return f.pageResult(ctx, payload)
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
