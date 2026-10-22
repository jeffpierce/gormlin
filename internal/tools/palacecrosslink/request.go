package palacecrosslink

// request.go — strict decoding and per-action field admission for
// palace_crosslink. Same header as family.go; split at a function boundary for
// CLAUDE.md's 300-line bound.
//
// "Strict decoding rejects unknown and trailing fields, and mutation requests
// omit query fields" (palace-crosslink.v1.md). Both halves of that sentence are
// enforced below, and the second half is enforced field by field rather than by
// ignoring what does not apply: a field that would have no effect on the chosen
// action is a REFUSAL, because an accepted field that does nothing is an
// unobserved state. The unlink action refuses bidirectional for exactly that
// reason — it is creation metadata, it cannot affect a removal, and it is part of
// the command's request digest, so silently dropping it would let two different
// payloads replay as one command.

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// argumentBound is the request bound. It is generous for a tuple-shaped request
// and small enough that a malformed blob is refused before it is parsed.
const argumentBound = 64 << 10

type request struct {
	Action           string   `json:"action"`
	Database         *string  `json:"database"`
	MemoryID         *int64   `json:"memory_id"`
	Databases        []string `json:"databases"`
	Offset           *int     `json:"offset"`
	Limit            *int     `json:"limit"`
	CommandID        *string  `json:"command_id"`
	SourceDB         *string  `json:"source_db"`
	SourceID         *int64   `json:"source_id"`
	TargetDB         *string  `json:"target_db"`
	TargetID         *int64   `json:"target_id"`
	RelationType     *string  `json:"relation_type"`
	Class            *int     `json:"class"`
	Strength         *float64 `json:"strength"`
	Bidirectional    *bool    `json:"bidirectional"`
	ExpectedRevision *uint64  `json:"expected_revision"`
}

func decode(raw json.RawMessage) (request, error) {
	if len(raw) == 0 {
		return request{}, invalid("Palace crosslink arguments are required")
	}
	if len(raw) > argumentBound {
		return request{}, invalid("Palace crosslink arguments exceed the request bound")
	}
	var p request
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return request{}, invalid("Palace crosslink arguments are invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return request{}, invalid("trailing Palace crosslink arguments")
	}
	switch p.Action {
	case "query":
		if p.Database == nil {
			return p, nil
		}
		return p, p.admitQuery(false)
	case "follow":
		return p, p.admitQuery(true)
	case "link":
		return p, p.admitMutation(true)
	case "unlink":
		return p, p.admitMutation(false)
	default:
		return request{}, invalid("action must be query, follow, link, or unlink")
	}
}

// admitQuery admits the read fields and refuses every mutation field. follow
// additionally requires the explicit database scope; query refuses it, because
// query resolves no foreign endpoint and a scope it cannot use would imply a read
// it never performs.
func (p request) admitQuery(follow bool) error {
	if err := p.refuseMutationFields(); err != nil {
		return err
	}
	if p.Database == nil || !nameOK(*p.Database) {
		return invalid("database must be a nonblank UTF-8 name up to 256 bytes")
	}
	if p.MemoryID == nil || *p.MemoryID < 1 {
		return invalid("memory_id must be a positive saved memory id")
	}
	if p.Offset != nil && *p.Offset < 0 {
		return invalid("offset must be nonnegative")
	}
	if p.Limit != nil && (*p.Limit < 0 || *p.Limit > 100) {
		return invalid("limit must be between 0 and 100")
	}
	if !follow {
		if p.Databases != nil {
			return invalid("query resolves no foreign endpoint; omit databases or use follow")
		}
		return nil
	}
	if len(p.Databases) == 0 {
		return invalid("follow requires databases: the explicit scope it may resolve endpoints in")
	}
	if len(p.Databases) > 16 {
		return invalid("databases may name at most 16 databases")
	}
	seen := make(map[string]struct{}, len(p.Databases))
	for _, name := range p.Databases {
		if !nameOK(name) {
			return invalid("every databases entry must be a nonblank UTF-8 name up to 256 bytes")
		}
		if _, duplicate := seen[name]; duplicate {
			return invalid("databases names one database twice")
		}
		seen[name] = struct{}{}
	}
	if _, ok := seen[*p.Database]; !ok {
		return invalid("databases must include the database being followed")
	}
	return nil
}

// admitMutation admits the tuple fields and refuses every query field. Strength
// is required on link and refused on unlink; bidirectional is optional on link
// and refused on unlink.
func (p request) admitMutation(link bool) error {
	if p.Database != nil || p.MemoryID != nil || p.Databases != nil || p.Offset != nil || p.Limit != nil {
		return invalid("a crosslink mutation omits the query fields database, memory_id, databases, offset and limit")
	}
	if p.CommandID == nil || strings.TrimSpace(*p.CommandID) == "" ||
		!utf8.ValidString(*p.CommandID) || len([]byte(*p.CommandID)) > 128 {
		return invalid("command_id must be a nonblank UTF-8 value up to 128 bytes")
	}
	if p.SourceDB == nil || !nameOK(*p.SourceDB) || p.TargetDB == nil || !nameOK(*p.TargetDB) {
		return invalid("source_db and target_db must be nonblank UTF-8 names up to 256 bytes")
	}
	if *p.SourceDB == *p.TargetDB {
		return invalid("source_db and target_db must differ; a same-database relationship belongs to palace_graph")
	}
	if p.SourceID == nil || *p.SourceID < 1 || p.TargetID == nil || *p.TargetID < 1 {
		return invalid("source_id and target_id must be positive saved memory ids")
	}
	if p.RelationType == nil || strings.TrimSpace(*p.RelationType) == "" ||
		!utf8.ValidString(*p.RelationType) || len([]byte(*p.RelationType)) > 256 {
		return invalid("relation_type must be one nonblank registered relation up to 256 bytes")
	}
	if p.Class == nil {
		return invalid("class is required; this surface accepts the semantic class only")
	}
	if p.ExpectedRevision == nil {
		return invalid("expected_revision is required; omit it and the edit is unfenced")
	}
	if link {
		if p.Strength == nil {
			return invalid("link requires strength")
		}
		return nil
	}
	if p.Strength != nil {
		return invalid("unlink names one exact tuple and takes no strength")
	}
	if p.Bidirectional != nil {
		return invalid("unlink names one exact tuple and takes no bidirectional flag")
	}
	return nil
}

// refuseMutationFields is the read half of "mutation requests omit query fields",
// stated in the other direction so neither shape can borrow the other's.
func (p request) refuseMutationFields() error {
	if p.CommandID != nil || p.SourceDB != nil || p.SourceID != nil || p.TargetDB != nil ||
		p.TargetID != nil || p.RelationType != nil || p.Class != nil || p.Strength != nil ||
		p.Bidirectional != nil || p.ExpectedRevision != nil {
		return invalid("a crosslink read omits the mutation fields command_id, source_db, source_id, " +
			"target_db, target_id, relation_type, class, strength, bidirectional and expected_revision")
	}
	return nil
}

func nameOK(name string) bool {
	return strings.TrimSpace(name) != "" && name == strings.TrimSpace(name) &&
		utf8.ValidString(name) && len([]byte(name)) <= 256
}

func (p request) query() seam.PalaceCrosslinkQuery {
	out := seam.PalaceCrosslinkQuery{Database: *p.Database, MemoryID: *p.MemoryID}
	if p.Offset != nil {
		out.Offset = *p.Offset
	}
	if p.Limit != nil {
		out.Limit = *p.Limit
	}
	return out
}

func (p request) follow() seam.PalaceCrosslinkFollow {
	out := seam.PalaceCrosslinkFollow{Database: *p.Database, MemoryID: *p.MemoryID,
		Databases: append([]string(nil), p.Databases...)}
	if p.Offset != nil {
		out.Offset = *p.Offset
	}
	if p.Limit != nil {
		out.Limit = *p.Limit
	}
	return out
}

func (p request) mutation() seam.PalaceCrosslinkMutation {
	out := seam.PalaceCrosslinkMutation{CommandID: *p.CommandID, Action: p.Action,
		SourceDB: *p.SourceDB, SourceID: *p.SourceID, TargetDB: *p.TargetDB, TargetID: *p.TargetID,
		RelationType: *p.RelationType, Class: *p.Class, ExpectedRevision: p.ExpectedRevision}
	if p.Strength != nil {
		strength := *p.Strength
		out.Strength = &strength
	}
	if p.Bidirectional != nil {
		out.Bidirectional = *p.Bidirectional
	}
	return out
}
