package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Snapshot-read refusal codes (the readsnap and dom extraction codes, as tool
// error codes). The message keeps the lowercase code and the next step.
const (
	CodeCursorInvalid       = "ERR-BROWSER-CURSOR-INVALID"
	CodeCursorStale         = "ERR-BROWSER-CURSOR-STALE"
	CodeSizeLimit           = "ERR-BROWSER-SIZE-LIMIT"
	CodeSelectorNoMatch     = "ERR-BROWSER-SELECTOR-NO-MATCH"
	CodeSelectorInvalid     = "ERR-BROWSER-SELECTOR-INVALID"
	CodeSelectorUnsupported = "ERR-BROWSER-SELECTOR-UNSUPPORTED"
	CodeTimeBudget          = "ERR-BROWSER-TIME-BUDGET"
)

var snapshotToolCodes = map[string]string{
	readsnap.CodeCursorInvalid: CodeCursorInvalid, readsnap.CodeCursorStale: CodeCursorStale,
	readsnap.CodeSizeLimit: CodeSizeLimit, readsnap.CodeSelectorNoMatch: CodeSelectorNoMatch,
	dom.ExtractSelectorInvalid: CodeSelectorInvalid, dom.ExtractSelectorUnsupported: CodeSelectorUnsupported,
	dom.ExtractTimeBudget: CodeTimeBudget,
}

// fallbackSnapshots serves a Family built without a shared store (tests and
// witness harnesses). Production passes Family.Snapshots.
var fallbackSnapshots struct {
	once  sync.Once
	store *readsnap.Store
}

func (f *Family) snapshotStore() *readsnap.Store {
	if f.Snapshots != nil {
		return f.Snapshots
	}
	fallbackSnapshots.once.Do(func() { fallbackSnapshots.store = readsnap.New(readsnap.Options{}) })
	return fallbackSnapshots.store
}

// snapshotReadError turns a failed snapshot read into the tool error. readsnap
// and dom already logged their typed refusals (cursor INFO, size_limit WARN,
// selector INFO); this adds the operation correlation. An AX tree over the
// native cap is WARN size_limit. A native timeout is INFO "browser read
// stopped by its caller" when the caller's own context ended
// (callerStoppedRead), else a time_budget refusal (timeBudgetRefusal); a
// cancel is INFO; a fresh tree read gets axReadRefusal; any other untyped
// failure goes to pageReadFailure (WARN when the tab changed under the read,
// ERROR when the read broke).
func snapshotReadError(ctx context.Context, action, kind, stage string, err error) *Error {
	execution := tools.ExecutionContextFrom(ctx)
	code := readsnap.CodeOf(err)
	var extract *dom.ExtractError
	if code == "" && errors.As(err, &extract) {
		code = extract.Code
	}
	if code == "" && action == accessibilityKind && readErrorCode(err) == "result_too_large" {
		// The native AX reader refused the raw tree before any parse
		// (internal/browser/cef/ax_read.go observedReadByteLimit).
		observed, limit := readErrorSize(err)
		slog.WarnContext(ctx, "browser read refused: content over the native read cap", "module", FamilyModule,
			"action", action, "kind", kind, "code", readsnap.CodeSizeLimit, "measured_bytes", observed, "cap_bytes", limit,
			"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID)
		measured := ""
		if observed > 0 {
			measured = fmt.Sprintf("%d bytes, ", observed)
		}
		if limit <= 0 {
			limit = 48 << 20
		}
		return newError(CodeSizeLimit, action, fmt.Sprintf("size_limit: Chromium's computed accessibility tree for this page is %sover the %d-byte native read cap; "+
			"use read_page (format text or elements, optionally with a selector) for this page", measured, limit), err)
	}
	if code == "" && readErrorCode(err) == "timeout" {
		if ctx.Err() != nil {
			return callerStoppedRead(ctx, action, kind, stage, err) // the caller's deadline, not the read's
		}
		return timeBudgetRefusal(ctx, action, kind, stage, err)
	}
	if tool, ok := snapshotToolCodes[code]; ok {
		slog.DebugContext(ctx, "browser read refusal correlated", "module", FamilyModule, "action", action, "kind", kind,
			"code", code, "stage", stage, "operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID)
		return newError(tool, action, err.Error(), err)
	}
	if code == "" {
		code = readErrorCode(err)
	}
	if code == "cancelled" || errors.Is(err, context.Canceled) {
		slog.InfoContext(ctx, "browser read cancelled", "module", FamilyModule, "action", action, "kind", kind,
			"stage", stage, "operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID)
		return newError(CodeUnknown, action, "page read cancelled", err)
	}
	if action == accessibilityKind && stage == "extract" {
		return axReadRefusal(ctx, kind, code, err) // a fresh tree read: typed, never a cursor hint
	}
	return pageReadFailure(ctx, action, kind, stage, code, err)
}

// pageReadFailure is the decision for any other untyped read failure. A cursor
// read (stage owner or cursor) can start over without its cursor. A fresh read
// has no cursor to drop, so it names the real cause and a next step that can
// work: WARN when the tab changed under the read, ERROR when the read broke.
func pageReadFailure(ctx context.Context, action, kind, stage, code string, err error) *Error {
	execution := tools.ExecutionContextFrom(ctx)
	cause := readErrorCause(err)
	if cause == "" {
		cause = dom.AccessibilityShapeCause(err)
	}
	if cause == "" && code == "read_failed" {
		cause = rootErrorType(err) // not a native read code: say what failed
	}
	attrs := []any{"module", FamilyModule, "action", action, "kind", kind, "stage", stage, "read_stage", readStage(err),
		"read_error_code", code, "cause", cause, "operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID}
	if stage == "owner" || stage == "cursor" {
		slog.ErrorContext(ctx, "browser read failed", attrs...)
		return newError(CodeUnknown, action, "page read failed: "+code+"; read again without a cursor", err)
	}
	detail := fmt.Sprintf("read_error_code=%s, stage=%s", code, stage)
	if cause != "" {
		detail += ", cause=" + cause
	}
	if axTabChanged[code] {
		slog.WarnContext(ctx, "browser read refused: the tab changed under the read", attrs...)
		return newError(CodeUnknown, action, "page read failed: the tab navigated, closed or was busy while it was read ("+
			detail+"); read again once the tab settles", err)
	}
	slog.ErrorContext(ctx, "browser read failed", attrs...)
	next := "pass a selector to read one container of the page, or use read_accessibility_tree for its roles and names"
	if action == accessibilityKind {
		next = "use read_page (format text or elements, optionally with a selector) for this page instead"
	}
	return newError(CodeUnknown, action, "page read failed ("+detail+"); "+next, err)
}

// rootErrorType names the innermost error's Go type, never its text, which
// can carry page data.
func rootErrorType(err error) string {
	for next := errors.Unwrap(err); next != nil; next = errors.Unwrap(err) {
		err = next
	}
	return fmt.Sprintf("%T", err)
}

// pagePayload is one served page. Fresh-read fields (form values, viewport,
// ready state, page_changed) are added by the caller.
func pagePayload(action, format, contentKey string, page readsnap.Page, fresh bool) map[string]any {
	payload := map[string]any{
		"action": action, "url": page.Meta.URL, "title": page.Meta.Title,
		"position": page.Position, "end": page.End, "page_size": page.Count, "limit": page.Limit,
		"snapshot_taken_at": page.TakenAt.UTC().Format(time.RFC3339Nano), "snapshot_age_ms": page.AgeMs,
		"served_from": "snapshot",
	}
	if fresh {
		payload["served_from"] = "fresh_snapshot"
	}
	if format != "" {
		payload["format"] = format
	}
	if page.Shape == readsnap.ShapeText {
		payload[contentKey], payload["total_chars"] = page.Text, page.Total
	} else {
		payload[contentKey], payload["total_items"] = page.Items, page.Total
	}
	if page.NextCursor != "" {
		payload["next_cursor"] = page.NextCursor
	}
	if page.PrevCursor != "" {
		payload["prev_cursor"] = page.PrevCursor
	}
	if page.Meta.Selector != "" {
		payload["selector"], payload["match_count"] = page.Meta.Selector, page.Meta.MatchCount
	}
	if page.Meta.Source != "" {
		payload["accessibility_source"] = page.Meta.Source
		ignored := map[string]any{"available": page.Meta.IgnoredNodesAvailable}
		if !page.Meta.IgnoredNodesAvailable {
			ignored["cause"] = page.Meta.IgnoredNodesCause
		}
		payload["ignored_nodes"] = ignored
		if len(page.Meta.UnavailableRoles) > 0 {
			payload["unavailable_roles"] = page.Meta.UnavailableRoles
		}
	}
	if page.OversizeItem {
		payload["oversize_item"] = true
	}
	return payload
}

// logPageServed is the tool call's one INFO: what was served, from which
// snapshot, and how the walk went. It never carries page content; selector
// is tool input and is reported only as present or not.
func logPageServed(ctx context.Context, action, owner string, page readsnap.Page, fresh bool, started time.Time, extra ...any) {
	execution := tools.ExecutionContextFrom(ctx)
	servedFrom := "snapshot"
	if fresh {
		servedFrom = "fresh_snapshot"
	}
	attrs := []any{"module", FamilyModule, "action", action, "kind", page.Kind, "owner", owner,
		"snapshot_id", page.SnapshotID, "served_from", servedFrom, "position", page.Position, "end", page.End,
		"count", page.Count, "total", page.Total, "page_bytes", page.ContentBytes, "oversize_item", page.OversizeItem,
		"walk_ms", page.Meta.Walk.WalkMs, "visited_nodes", page.Meta.Walk.VisitedNodes,
		"selector_present", page.Meta.Selector != "", "match_count", page.Meta.MatchCount,
		"has_next", page.NextCursor != "", "has_prev", page.PrevCursor != "", "snapshot_age_ms", page.AgeMs,
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID,
		"config_revision", execution.ConfigRevision.String(), "elapsed_ms", time.Since(started).Milliseconds()}
	slog.InfoContext(ctx, "browser read served", append(attrs, extra...)...)
}
