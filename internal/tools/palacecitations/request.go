package palacecitations

// request.go — strict decoding and the per-action field partition for
// palace_citations' read actions. Same header as family.go; a named split at a
// function boundary for the 300-line file limit.
//
// Gormlin-native; nothing ported.
//
// ★ THE PARTITION IS THE DECODER'S, NOT A HAND-WRITTEN EXCLUSION LIST.
// internal/seam/palace_citations.go declares ONE query struct carrying every
// action's fields, because the wire shape is one schema with an `action`
// discriminator. That is the right wire shape and the wrong decode shape: a
// single strict decode into it would accept `memory_id` on a `stats` call and
// silently ignore it. the contract requires "Strict JSON decoding,
// bounded payloads, unknown and trailing fields rejected", and an accepted field
// that does nothing is an unobserved state, so each action decodes into its OWN
// struct with DisallowUnknownFields and is then mapped onto the one seam query.
// The refusal falls out of the shape.
//
//	forward:   action, databases, database, memory_id, limit, cursor.
//	           include_archived is REFUSED — see below.
//	backlinks: action, databases, database, memory_id, include_archived, limit, cursor.
//	stats:     action, databases.
//	drift:     action, databases, limit, cursor.
//	dangling:  action, databases, limit, cursor.
//
// ★ WHY include_archived IS REFUSED ON forward AND ACCEPTED ON backlinks. The
// contract filters on the SOURCE's archive state, and internal/palace applies it
// in exactly one place — citation_backlinks.go's visibleLocked, reached by
// backlinks and by nothing else (citation_service.go's forward never reads the
// field). forward names one specific, already-identified source memory, so its
// own archive state does not hide its postings: the caller is asking about that
// memory, not discovering it through a filtered listing. Accepting the flag there
// would let a caller believe they had filtered a page that was never filtered.
// The projection counts archived sources instead of filtering them on
// stats, drift and dangling, so the flag has no meaning on those actions.
//
// ★ ABSENT AND ZERO ARE THE SAME THING HERE, ON PURPOSE. Nothing in this file is
// a pointer. The projection's ZERO VALUE IS the contract's documented default and
// the projection applies it: `limit` 0 means the default of 50
// (citation_service.go's own `if limit == 0 { limit = citationDefaultLimit }`),
// and `include_archived` is documented as false by default. A pointer here would
// let this leaf see a distinction the projection does not have, and the only use
// for it would be to fill a default the projection already owns.

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	actionForward   = "forward"
	actionBacklinks = "backlinks"
	actionStats     = "stats"
	actionDrift     = "drift"
	actionDangling  = "dangling"
)

// forwardRequest is action `forward`: one already-identified source memory's
// outgoing postings. It has no include_archived field, for the reason in the file
// header.
type forwardRequest struct {
	Action    string   `json:"action"`
	Databases []string `json:"databases"`
	Database  string   `json:"database"`
	MemoryID  int64    `json:"memory_id"`
	Limit     int      `json:"limit"`
	Cursor    string   `json:"cursor"`
}

// backlinksRequest is action `backlinks`: which memories cite one target ref.
// This is the one action whose page is discovered rather than named, so it is the
// one action include_archived means anything on.
type backlinksRequest struct {
	Action          string   `json:"action"`
	Databases       []string `json:"databases"`
	Database        string   `json:"database"`
	MemoryID        int64    `json:"memory_id"`
	IncludeArchived bool     `json:"include_archived"`
	Limit           int      `json:"limit"`
	Cursor          string   `json:"cursor"`
}

// scopeRequest is stats, a whole-scope aggregate with no paging fields.
type scopeRequest struct {
	Action    string   `json:"action"`
	Databases []string `json:"databases"`
}

// pageRequest is drift and dangling: paged inspection of an explicit scope.
type pageRequest struct {
	Action    string   `json:"action"`
	Databases []string `json:"databases"`
	Limit     int      `json:"limit"`
	Cursor    string   `json:"cursor"`
}

// actionProbe reads ONLY the action, so the handler can route to the right strict
// decode without the probe rejecting a field that belongs to the shape it has not
// chosen yet.
type actionProbe struct {
	Action string `json:"action"`
}

// decodeAction applies the request bound and reads the action, so an oversized
// payload is refused once before any shape is attempted.
func decodeAction(raw []byte) (string, error) {
	if len(raw) > maxArguments {
		return "", invalid("Palace citations arguments exceed the request bound")
	}
	var probe actionProbe
	if err := json.Unmarshal(raw, &probe); err != nil {
		return "", invalid("Palace citations arguments are invalid JSON")
	}
	switch probe.Action {
	case actionForward, actionBacklinks, actionStats, actionDrift, actionDangling, actionRepair:
		return probe.Action, nil
	default:
		return "", invalid("action must be forward, backlinks, stats, drift, dangling or repair")
	}
}

// decodeQuery applies the action's own strict shape and maps it onto the one seam
// query. Slices are copied so the projection never holds the decoder's backing
// store, and an absent scope stays nil so the projection's own "at least one
// database" refusal sees absence as absence rather than as an empty list this
// leaf substituted.
func decodeQuery(raw []byte, action string) (seam.PalaceCitationsQuery, error) {
	switch action {
	case actionForward:
		var p forwardRequest
		if err := strictDecode(raw, &p, actionForward,
			"forward takes action, databases, database, memory_id, limit and cursor only; include_archived filters a discovered page and belongs to backlinks"); err != nil {
			return seam.PalaceCitationsQuery{}, err
		}
		return seam.PalaceCitationsQuery{Action: actionForward, Databases: copyNames(p.Databases),
			Database: p.Database, MemoryID: p.MemoryID, Limit: p.Limit, Cursor: p.Cursor}, nil
	case actionBacklinks:
		var p backlinksRequest
		if err := strictDecode(raw, &p, actionBacklinks,
			"backlinks takes action, databases, database, memory_id, include_archived, limit and cursor only"); err != nil {
			return seam.PalaceCitationsQuery{}, err
		}
		return seam.PalaceCitationsQuery{Action: actionBacklinks, Databases: copyNames(p.Databases),
			Database: p.Database, MemoryID: p.MemoryID, IncludeArchived: p.IncludeArchived, Limit: p.Limit, Cursor: p.Cursor}, nil
	case actionDrift, actionDangling:
		var p pageRequest
		if err := strictDecode(raw, &p, action, action+" takes action, databases, limit and cursor only"); err != nil {
			return seam.PalaceCitationsQuery{}, err
		}
		if p.Action != action {
			return seam.PalaceCitationsQuery{}, invalid("action must be " + action)
		}
		return seam.PalaceCitationsQuery{Action: action, Databases: copyNames(p.Databases), Limit: p.Limit, Cursor: p.Cursor}, nil
	case actionStats:
		var p scopeRequest
		if err := strictDecode(raw, &p, action,
			action+" takes action and databases only; it is a whole-scope aggregate, so database, memory_id, include_archived, limit and cursor are refused"); err != nil {
			return seam.PalaceCitationsQuery{}, err
		}
		if p.Action != action {
			return seam.PalaceCitationsQuery{}, invalid("action must be " + action)
		}
		return seam.PalaceCitationsQuery{Action: action, Databases: copyNames(p.Databases)}, nil
	default:
		return seam.PalaceCitationsQuery{}, invalid("unknown Palace citations action")
	}
}

func copyNames(names []string) []string {
	if names == nil {
		return nil
	}
	return append([]string(nil), names...)
}

// strictDecode is the one decode every action shares: unknown-field and
// trailing-JSON refusal. action names the caller in the refusal and shape says
// what that shape accepts, including which OTHER action a rejected field belongs
// to, so a caller who reached for the wrong shape is told where it lives.
func strictDecode(raw []byte, target any, action, shape string) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return invalid("Palace citations " + action + " arguments are invalid; " + shape)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return invalid("trailing Palace citations " + action + " arguments")
	}
	return nil
}
