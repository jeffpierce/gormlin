package readsnap

import (
	"encoding/json"
	"time"
)

// Page is one served page of a snapshot. Text pages fill Text; items pages fill
// Items. Position and End are UTF-16 offsets (text) or item indexes (items);
// Count = End - Position is the page size served, Limit the size asked for.
// Total is exact: total_chars (UTF-16 units) or total_items of the snapshot.
// NextCursor is empty on the last page, PrevCursor on the first.
type Page struct {
	SnapshotID   string
	Kind         string
	Shape        Shape
	Text         string
	Items        []json.RawMessage
	Position     int
	End          int
	Count        int
	Limit        int
	Total        int
	ContentBytes int  // bytes of this page's content
	OversizeItem bool // one item above ItemPageBudgetBytes, served alone
	NextCursor   string
	PrevCursor   string
	TakenAt      time.Time // snapshot_taken_at
	AgeMs        int64     // snapshot_age_ms at serve time
	Meta         Meta      // url, title, selector + match_count, walk stats
}

func (s *Store) serve(e *entry, dir string, pos, limit int, now time.Time) Page {
	p := Page{SnapshotID: e.id, Kind: e.kind, Shape: e.shape, Total: e.total(), TakenAt: e.meta.TakenAt,
		AgeMs: now.Sub(e.meta.TakenAt).Milliseconds(), Meta: e.meta}
	if pos < 0 {
		pos = 0
	}
	switch e.shape {
	case ShapeText:
		if limit <= 0 {
			limit = DefaultTextPageUnits
		}
		sp := e.text.forward(pos, limit)
		if dir == dirBackward {
			sp = e.text.backward(pos, limit)
		}
		p.Text, p.Position, p.End, p.ContentBytes = e.text.text(sp), sp.su, sp.eu, sp.eb-sp.sb
	case ShapeItems:
		if limit <= 0 {
			limit = DefaultItemsPerPage
		}
		sp := forwardItems(e.items, pos, limit, ItemPageBudgetBytes)
		if dir == dirBackward {
			sp = backwardItems(e.items, pos, limit, ItemPageBudgetBytes)
		}
		// Full slice expression: a caller's append cannot write into the snapshot.
		p.Items, p.Position, p.End = e.items[sp.start:sp.end:sp.end], sp.start, sp.end
		p.ContentBytes, p.OversizeItem = sp.bytes, sp.oversize
	}
	p.Count, p.Limit = p.End-p.Position, limit
	if p.End < p.Total {
		p.NextCursor = s.mint(cursorPayload{Snapshot: e.id, Kind: e.kind, Owner: e.owner,
			Pos: p.End, Dir: dirForward, Limit: limit})
	}
	if p.Position > 0 {
		p.PrevCursor = s.mint(cursorPayload{Snapshot: e.id, Kind: e.kind, Owner: e.owner,
			Pos: p.Position, Dir: dirBackward, Limit: limit})
	}
	return p
}

// logPage is DEBUG: the tool layer that called Put or Page owns the call's one
// INFO (with its operation correlation). It never carries page content.
func (s *Store) logPage(msg string, e *entry, p Page, dir string) {
	direction := "forward"
	if dir == dirBackward {
		direction = "backward"
	}
	s.log.Debug(msg, "module", "browser", "component", "readsnap", "kind", e.kind, "owner", e.owner,
		"snapshot_id", e.id, "shape", string(e.shape), "direction", direction,
		"position", p.Position, "end", p.End, "count", p.Count, "total", p.Total,
		"page_bytes", p.ContentBytes, "snapshot_bytes", e.bytes, "oversize_item", p.OversizeItem,
		"walk_ms", e.meta.Walk.WalkMs, "visited_nodes", e.meta.Walk.VisitedNodes,
		"selector_present", e.meta.Selector != "", "match_count", e.meta.MatchCount,
		"has_next", p.NextCursor != "", "has_prev", p.PrevCursor != "", "snapshot_age_ms", p.AgeMs)
}

// logRefused is the INFO for a cursor the caller is told to drop.
func (s *Store) logRefused(req PageRequest, snapshotID string, err *Error) {
	s.log.Info("browser read cursor refused", "module", "browser", "component", "readsnap",
		"code", err.Code, "reason", err.Reason, "owner", req.Owner, "kind", req.Kind,
		"snapshot_id", snapshotID, "cursor_bytes", len(req.Cursor))
}
