package browser

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// SnapshotDOM is the whole-page read port behind read_page. SnapshotOwner
// names the tab a cursor must belong to without touching the page;
// ExtractPage walks the page once and names the tab it walked.
type SnapshotDOM interface {
	SnapshotOwner(ctx context.Context) (string, error)
	ExtractPage(ctx context.Context, req dom.ExtractRequest) (string, dom.Extraction, error)
}

// readPage serves read_page from the snapshot store: no cursor takes a fresh
// snapshot (one walk of the whole page) and returns its first page, the page
// at offset, or the last page with from_end; a cursor serves another page of
// that snapshot with no new walk, so pages stay consistent while the live
// page keeps changing.
func (f *Family) readPage(ctx context.Context, params map[string]any) (tools.ToolResult, error) {
	const action = "read_page"
	started := time.Now()
	format := stringParam(params, "format")
	if format == "" {
		format = "text"
	}
	if format != "text" && format != "elements" {
		return tools.ToolResult{}, newError(CodeUnknown, action, "unsupported page format", nil)
	}
	args, err := parseSnapshotArgs(params, format, format == "elements")
	if err != nil {
		execution := tools.ExecutionContextFrom(ctx)
		slog.InfoContext(ctx, "browser page read refused", "module", FamilyModule, "action", action,
			"operation_id", string(execution.OperationID), "tool_call_id", execution.ToolCallID, "format", format, "cause", err)
		return tools.ToolResult{}, newError(CodeUnknown, action, err.Error(), err)
	}
	reader, ok := f.DOM.(SnapshotDOM)
	if !ok {
		return tools.ToolResult{}, newError(CodeUnknown, action, "whole-page reader is unavailable", nil)
	}
	kind, store := action+"."+format, f.snapshotStore()
	if args.cursor != "" {
		owner, err := reader.SnapshotOwner(ctx)
		if err != nil {
			return tools.ToolResult{}, snapshotReadError(ctx, action, kind, "owner", err)
		}
		page, err := store.Page(readsnap.PageRequest{Owner: owner, Kind: kind, Cursor: args.cursor, Limit: args.limit})
		if err != nil {
			return tools.ToolResult{}, snapshotReadError(ctx, action, kind, "cursor", err)
		}
		if err := f.refuseSnapshot(ctx, action, page.Meta.URL, page.Meta.Run); err != nil {
			return tools.ToolResult{}, err
		}
		logPageServed(ctx, action, owner, page, false, started)
		return f.pageResult(ctx, pagePayload(action, format, "content", page, false))
	}
	var (
		owner      string
		extraction dom.Extraction
		page       readsnap.Page
		rereads    int
	)
	for {
		// The epoch is captured before the walk: a navigation that commits
		// after it makes the Put refuse instead of storing the old document.
		epoch := store.Epoch()
		owner, extraction, err = reader.ExtractPage(ctx, dom.ExtractRequest{Kind: format, Selector: args.selector})
		if err != nil {
			return tools.ToolResult{}, snapshotReadError(ctx, action, kind, "extract", err)
		}
		if stepLeftDocument(ctx, extraction.Context) {
			return tools.ToolResult{}, pageReplaced(action)
		}
		// The URL the walk reports is the document it actually read; one
		// outside the project read boundary is refused before it is stored.
		if tools.ReadBoundaryFrom(ctx) != nil {
			if err := f.refuseFileDocument(ctx, action, "walked_document", extraction.URL); err != nil {
				return tools.ToolResult{}, err
			}
		}
		page, err = putExtraction(store, readsnap.PutRequest{Owner: owner, Kind: kind, Position: args.offset,
			FromEnd: args.fromEnd, Limit: args.limit, Epoch: epoch, Meta: readsnap.Meta{URL: extraction.URL, Run: snapshotRun(ctx),
				Title: extraction.Title, Selector: args.selector, MatchCount: extraction.MatchCount,
				Walk: readsnap.WalkStats{VisitedNodes: extraction.Stats.VisitedNodes, WalkMs: extraction.Stats.WalkMS}}}, format, extraction)
		if err == nil {
			break
		}
		again, refusal := rereadAfterInvalidation(ctx, action, kind, owner, err, &rereads)
		if refusal != nil {
			return tools.ToolResult{}, refusal
		}
		if !again {
			return tools.ToolResult{}, snapshotReadError(ctx, action, kind, "store", err)
		}
	}
	payload := pagePayload(action, format, "content", page, true)
	payload["document_ready_state"], payload["form_values"] = extraction.DocumentReadyState, extraction.FormValues
	if extraction.Viewport != nil {
		payload["viewport"] = extraction.Viewport
	}
	if len(extraction.LabelClips) > 0 {
		payload["label_clips"] = extraction.LabelClips
	}
	if note := f.notePageRead(ctx, action, extraction.Context, extraction.URL); note != "" {
		payload["page_changed"] = note
	}
	logPageServed(ctx, action, owner, page, true, started, "browser_id", extraction.Context.BrowserID,
		"frame_id", extraction.Context.FrameID, "renderer_id", extraction.Context.RendererID,
		"context_id", extraction.Context.ContextID, "root_tag", extraction.RootTag, "snapshot_content_bytes", extraction.Stats.ContentBytes,
		"chunks", extraction.Stats.Chunks, "transfer_ms", extraction.Stats.TransferMS, "rereads", rereads,
		"deep_text_nodes_skipped", extraction.Stats.DeepTextNodesSkipped,
		"form_values_read", extraction.FormValues.Read, "form_values_withheld", extraction.FormValues.Withheld)
	f.logReadHostSnapshot(ctx, action, page.SnapshotID)
	return f.pageResult(ctx, payload)
}

func (f *Family) pageResult(ctx context.Context, payload map[string]any) (tools.ToolResult, error) {
	result, err := tools.JSONResult(payload)
	if err != nil {
		return tools.ToolResult{}, err
	}
	action, _ := payload["action"].(string)
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), result)
}

// putExtraction stores one walk as text or element items.
func putExtraction(store *readsnap.Store, request readsnap.PutRequest, format string, extraction dom.Extraction) (readsnap.Page, error) {
	if format == "text" {
		return store.PutText(request, extraction.Text)
	}
	items, err := encodeItems(extraction.Elements)
	if err != nil {
		return readsnap.Page{}, err
	}
	return store.PutItems(request, items)
}

// encodeItems turns each element or node into one snapshot item.
func encodeItems[T any](values []T) ([]json.RawMessage, error) {
	items := make([]json.RawMessage, 0, len(values))
	for i := range values {
		raw, err := json.Marshal(values[i])
		if err != nil {
			return nil, err
		}
		items = append(items, raw)
	}
	return items, nil
}

// logReadHostSnapshot records the host's tab observation after a fresh read
// (DEBUG: the read's INFO is the tool's "browser read served").
func (f *Family) logReadHostSnapshot(ctx context.Context, action, snapshotID string) {
	if f.ReadHostSnapshot == nil || !slog.Default().Enabled(ctx, slog.LevelDebug) {
		return
	}
	host, execution := f.ReadHostSnapshot(), tools.ExecutionContextFrom(ctx)
	slog.DebugContext(ctx, "browser page read host snapshot", "module", FamilyModule, "action", action,
		"operation_id", string(execution.OperationID), "tool_call_id", execution.ToolCallID, "snapshot_id", snapshotID,
		"target_id", host.TargetID, "controller_generation", host.ControllerGeneration,
		"host_observed_at", host.ObservedAt, "browser_observation_revision", host.BrowserObservation.Revision,
		"document_revision", host.BrowserObservation.DocumentRevision, "loading", host.BrowserObservation.Loading,
		"ownership_revision", host.Ownership.Revision, "owner_state", host.Ownership.State, "dom_association", host.DOMAssociation)
}
