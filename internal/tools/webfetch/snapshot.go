package webfetch

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// snapshotKind binds fetch_page cursors: a read_page cursor (another store,
// another kind) is refused as ERR-WEB-FETCH-CURSOR-INVALID here.
const snapshotKind = "fetch_page.text"

// sharedSnapshots is the fetch tool's own store (fetch snapshots have no tab).
// It is built on first use, so its logger is the process default by then.
// Bounds are the contract's: 8 MiB per snapshot, 64 MiB total, 10 min idle TTL, LRU.
var sharedSnapshots = sync.OnceValue(func() *readsnap.Store { return readsnap.New(readsnap.Options{}) })

// Cursor wire, version 1: "wf1." + fetch_id + "." + readsnap cursor. The
// readsnap cursor is signed and bound to snapshotOwner(agent, fetch_id); the
// prefix only carries the fetch id so the store can be asked for that owner.
// An edited fetch id therefore fails the store's owner check.
const cursorPrefix = "wf1."

// snapshotOwner is one fetch, as seen by one agent: another agent's call with
// this cursor is refused (wrong_owner) rather than bypassing its egress check.
func snapshotOwner(agent, fetchID string) string { return agent + "|" + fetchID }

func wrapCursor(fetchID, inner string) string {
	if inner == "" {
		return ""
	}
	return cursorPrefix + fetchID + "." + inner
}

func unwrapCursor(c string) (fetchID, inner string, ok bool) {
	rest, found := strings.CutPrefix(c, cursorPrefix)
	if !found {
		return "", "", false
	}
	fetchID, inner, found = strings.Cut(rest, ".")
	if !found || inner == "" || len(fetchID) != 36 || uuid.Validate(fetchID) != nil {
		return "", "", false
	}
	return fetchID, inner, true
}

// servePage answers a cursor call from its snapshot: no gate slot is taken and
// no browser is opened, so it cannot wait behind or crowd out real fetches.
func servePage(ctx context.Context, store *readsnap.Store, req request, began time.Time) (tools.ToolResult, error) {
	fetchID, inner, ok := unwrapCursor(req.Cursor)
	if !ok {
		version := ""
		if v, _, cut := strings.Cut(req.Cursor, "."); cut && len(v) <= 8 {
			version = v
		}
		reason := readsnap.InvalidMalformed
		if strings.HasPrefix(req.Cursor, "wf") && version != "wf1" {
			reason = readsnap.InvalidVersion
		}
		slog.InfoContext(ctx, "web_fetch cursor refused", "module", module, "code", codeCursorInvalid,
			"reason", reason, "cursor_bytes", len(req.Cursor), "fetch_slot", "not_taken", "pages_opened", 0)
		return refuse(ctx, "", "", cursorInvalid(reason), began)
	}
	p, err := store.Page(readsnap.PageRequest{Owner: snapshotOwner(callerAgent(ctx), fetchID), Kind: snapshotKind, Cursor: inner, Limit: req.Limit})
	if err != nil {
		return refuse(ctx, fetchID, "", snapFailure(err), began)
	}
	slog.InfoContext(ctx, "web_fetch page served from snapshot", "module", module, "fetch_id", fetchID,
		"outcome", "ok", "source", "snapshot", "fetch_slot", "not_taken", "pages_opened", 0,
		"snapshot_id", p.SnapshotID, "position", p.Position, "end", p.End, "page_chars", p.Count,
		"total_chars", p.Total, "page_bytes", p.ContentBytes, "limit", p.Limit,
		"selector_present", p.Meta.Selector != "", "match_count", p.Meta.MatchCount,
		"has_next", p.NextCursor != "", "has_prev", p.PrevCursor != "", "snapshot_age_ms", p.AgeMs,
		"duration_ms", time.Since(began).Milliseconds())
	return pageResult(ctx, fetchID, p, "source=snapshot fetch_slot=not_taken", "")
}
