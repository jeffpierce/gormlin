package palaceindex

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Every optional field is a pointer so "absent" and "present and zero" stay
// distinguishable: that is what lets the decoder enforce the field partition
// between the four run actions and the coverage read, instead of silently
// ignoring a field the caller believed it had set.
type request struct {
	Action      string  `json:"action"`
	Database    string  `json:"database"`
	CommandID   *string `json:"command_id"`
	Archive     *string `json:"archive"`
	Mode        *string `json:"mode"`
	RunID       *string `json:"run_id"`
	IssueOffset *int    `json:"issue_offset"`
	Freshness   *string `json:"freshness"`
	SampleLimit *int    `json:"sample_limit"`
}

func decode(raw json.RawMessage) (request, error) {
	if len(raw) > 64<<10 {
		return request{}, invalid("Palace index arguments exceed the request bound")
	}
	var p request
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return request{}, invalid("Palace index arguments are invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return request{}, invalid("trailing Palace index arguments")
	}
	if p.Action != "start" && p.Action != "status" && p.Action != "stop" && p.Action != "resume" && p.Action != "coverage" {
		return request{}, invalid("action must be start, status, stop, resume, or coverage")
	}
	// The coverage read carries no run field and no run action carries a coverage
	// field. Refusing in both directions is the point: a caller that asked for
	// coverage with sample_limit meant it, and a caller that asked for status with
	// sample_limit has a mistaken model of this tool and should be told, not served
	// a reply that quietly dropped the field.
	if p.Action != "coverage" && (p.Freshness != nil || p.SampleLimit != nil) {
		return request{}, invalid("freshness and sample_limit belong to the coverage action alone")
	}
	if (p.Database != "" && strings.TrimSpace(p.Database) == "") || !utf8.ValidString(p.Database) || len([]byte(p.Database)) > 256 {
		return request{}, invalid("database must be a nonblank UTF-8 name up to 256 bytes")
	}
	if p.CommandID != nil && (strings.TrimSpace(*p.CommandID) == "" || !utf8.ValidString(*p.CommandID) || len([]byte(*p.CommandID)) > 128) {
		return request{}, invalid("command_id must be a nonblank UTF-8 value up to 128 bytes")
	}
	if p.RunID != nil && (strings.TrimSpace(*p.RunID) == "" || !utf8.ValidString(*p.RunID) || len([]byte(*p.RunID)) > 128) {
		return request{}, invalid("run_id must be a nonblank UTF-8 value up to 128 bytes")
	}
	if p.IssueOffset != nil && *p.IssueOffset < 0 {
		return request{}, invalid("issue_offset must be nonnegative")
	}
	switch p.Action {
	case "start":
		if p.CommandID == nil || p.RunID != nil || p.IssueOffset != nil {
			return request{}, invalid("start requires command_id and only optional archive/mode")
		}
		archive, mode := "active", "missing"
		if p.Archive != nil {
			archive = *p.Archive
		}
		if p.Mode != nil {
			mode = *p.Mode
		}
		if archive != "active" && archive != "archived" && archive != "all" {
			return request{}, invalid("archive must be active, archived, or all")
		}
		if mode != "missing" && mode != "repair" && mode != "all" {
			return request{}, invalid("mode must be missing, repair, or all")
		}
	case "status":
		if p.CommandID != nil || p.Archive != nil || p.Mode != nil {
			return request{}, invalid("status accepts only database, optional run_id, and issue_offset")
		}
	case "stop", "resume":
		// Both act at once and are safe to repeat: run_id is optional (the
		// current run) and a missing command_id is minted.
		if p.Archive != nil || p.Mode != nil || p.IssueOffset != nil {
			return request{}, invalid("stop and resume take only optional run_id and command_id")
		}
		if p.CommandID == nil {
			minted := "palace-index-" + string(seam.NewOpaqueID())
			p.CommandID = &minted
		}
	case "coverage":
		if p.CommandID != nil || p.Archive != nil || p.Mode != nil || p.RunID != nil ||
			p.IssueOffset != nil {
			return request{}, invalid("coverage accepts only database, optional freshness, and sample_limit")
		}
		if p.Freshness != nil && *p.Freshness != "current" && *p.Freshness != "stamped" {
			return request{}, invalid("freshness must be current or stamped")
		}
		// 0..100 is the contract's sample bound. An out-of-range request is
		// refused rather than clamped, so a caller never reads a shorter sample
		// page as the one it asked for.
		if p.SampleLimit != nil && (*p.SampleLimit < 0 || *p.SampleLimit > 100) {
			return request{}, invalid("sample_limit must be between 0 and 100")
		}
	}
	return p, nil
}

func (p request) start() seam.PalaceIndexStart {
	archive, mode := "active", "missing"
	if p.Archive != nil {
		archive = *p.Archive
	}
	if p.Mode != nil {
		mode = *p.Mode
	}
	return seam.PalaceIndexStart{CommandID: *p.CommandID, Database: p.Database, Archive: seam.PalaceArchive(archive), Mode: seam.PalaceIndexMode(mode)}
}

func (p request) query() seam.PalaceIndexQuery {
	q := seam.PalaceIndexQuery{Database: p.Database}
	if p.RunID != nil {
		q.RunID = *p.RunID
	}
	if p.IssueOffset != nil {
		q.IssueOffset = *p.IssueOffset
	}
	return q
}

// coverage builds the seam query. An absent freshness travels as the empty string
// so the projection applies its own documented default (stamped) — this leaf does
// not restate that default and cannot drift from it.
func (p request) coverage() seam.PalaceIndexCoverageQuery {
	// The coverage reader trims the name itself; trimming here makes the value
	// the access request reports identical to the value the reader acts on.
	q := seam.PalaceIndexCoverageQuery{Database: strings.TrimSpace(p.Database)}
	if p.Freshness != nil {
		q.Freshness = *p.Freshness
	}
	if p.SampleLimit != nil {
		q.SampleLimit = *p.SampleLimit
	}
	return q
}

func (p request) control() seam.PalaceIndexControl {
	c := seam.PalaceIndexControl{CommandID: *p.CommandID, Database: p.Database, Action: seam.PalaceIndexAction(p.Action)}
	if p.RunID != nil {
		c.RunID = *p.RunID
	}
	return c
}

func invalid(message string) error {
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message}
}
