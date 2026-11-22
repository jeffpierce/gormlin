package palacememory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxArguments = seam.PalaceMemoryMaxJSONBytes

type request struct {
	Action          string      `json:"action"`
	Database        string      `json:"database"`
	Text            string      `json:"text"`
	Archive         string      `json:"archive"`
	Offset          *int        `json:"offset"`
	Limit           *int        `json:"limit"`
	MemoryID        *int64      `json:"memory_id"`
	OffsetBytes     *int        `json:"offset_bytes"`
	MaxBytes        *int        `json:"max_bytes"`
	CommandID       string      `json:"command_id"`
	ExpectedUpdated string      `json:"expected_updated_at"`
	Memory          memoryInput `json:"memory"`
}

// memoryInput: an id inside memory (id or memory_id) means the same entry as
// the top-level memory_id, so it is accepted wherever the caller put it.
type memoryInput struct {
	ID           *int64          `json:"id,omitempty"`
	MemoryID     *int64          `json:"memory_id,omitempty"`
	CreatedAt    string          `json:"created_at"`
	UpdatedAt    string          `json:"updated_at"`
	MemoryType   string          `json:"memory_type"`
	Subject      string          `json:"subject"`
	Content      *string         `json:"content"`            // nil = omitted: an update keeps the stored content
	Keywords     []string        `json:"keywords,omitempty"` // nil = omitted: an update keeps the stored list; [] clears it
	Tags         []string        `json:"tags,omitempty"`     // nil = omitted: an update keeps the stored list; [] clears it
	Foundational *bool           `json:"foundational"`       // nil = omitted: an update keeps the stored flag; false sets it
	Archived     bool            `json:"archived"`
	WrittenBy    *seam.WrittenBy `json:"written_by,omitempty"`
}

// contentValue is the text to write; an omitted content is "" and the caller
// must pair it with KeepContent so it is never stored as empty.
func (m memoryInput) contentValue() string {
	if m.Content == nil {
		return ""
	}
	return *m.Content
}

func (m memoryInput) canonical(id int64) seam.PalaceMemory {
	return seam.PalaceMemory{ID: id, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt, MemoryType: m.MemoryType,
		Subject: m.Subject, Content: m.contentValue(), Keywords: m.Keywords, Tags: m.Tags, Foundational: m.Foundational != nil && *m.Foundational,
		Archived: m.Archived, WrittenBy: m.WrittenBy}
}

func decode(raw json.RawMessage) (request, error) {
	if len(raw) > maxArguments {
		return request{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace memory arguments exceed the Palace content JSON bound"}
	}
	var p request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return request{}, explainDecodeError(err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return request{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "trailing Palace memory arguments"}
	}
	if p.Action == "" {
		return request{}, invalid("action is required")
	}
	if p.Action != "query" && p.Action != "get" && p.Action != "save" && p.Action != "delete" && p.Action != "databases" {
		return request{}, invalid("unknown action")
	}
	if p.Action == "databases" {
		// The one action with no target. A supplied database is REFUSED rather
		// than ignored: accepting a field this action cannot honour would read as
		// a scoped catalog read, and strict decoding is this family's discipline
		// everywhere else (databases.go).
		if p.Database != "" {
			return request{}, invalid("databases takes no database")
		}
		return p, nil
	}
	if err := boundedText("database", p.Database, 256, false); err != nil {
		return request{}, err
	}
	if err := p.normalizeMemoryID(); err != nil {
		return request{}, err
	}
	switch p.Action {
	case "query":
		if err := validateQuery(&p); err != nil {
			return request{}, err
		}
	case "get":
		if *p.MemoryID <= 0 {
			return request{}, invalid("memory_id must be positive")
		}
		if err := boundedText("expected_updated_at", p.ExpectedUpdated, 128, false); err != nil {
			return request{}, err
		}
		if err := validateRange(&p); err != nil {
			return request{}, err
		}
	case "save", "delete":
		if err := validateMutation(&p); err != nil {
			return request{}, err
		}
	}
	return p, nil
}

// normalizeMemoryID takes the entry number from memory_id, memory.id or
// memory.memory_id. Only two different numbers are refused: then the target
// really is unknown.
func (p *request) normalizeMemoryID() error {
	var id *int64
	for _, candidate := range []*int64{p.MemoryID, p.Memory.ID, p.Memory.MemoryID} {
		if candidate == nil {
			continue
		}
		if id != nil && *id != *candidate {
			return invalid(fmt.Sprintf("two different memory ids were given (%d and %d); send one", *id, *candidate))
		}
		id = candidate
	}
	value := int64(0)
	if id != nil {
		value = *id
	}
	p.MemoryID = &value
	return nil
}

func explainDecodeError(err error) error {
	const unknownPrefix = "json: unknown field "
	if strings.HasPrefix(err.Error(), unknownPrefix) {
		field, parseErr := strconv.Unquote(strings.TrimPrefix(err.Error(), unknownPrefix))
		if parseErr == nil {
			if field == "expected_updated_at" {
				return invalid("expected_updated_at belongs at the request level, beside memory, not inside memory")
			}
			if field == "id" {
				// memory.id is accepted inside memory; at the top level the field is memory_id.
				return invalid("unknown field \"id\"; did you mean memory_id?")
			}
			if len(field) > 96 {
				field = field[:96] + "…"
			}
			return invalid("unknown Palace memory field " + strconv.Quote(field))
		}
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		field := typeErr.Field
		if field == "" {
			field = "request"
		}
		return invalid(fmt.Sprintf("Palace memory field %q expects %s, received %s", field, typeErr.Type, typeErr.Value))
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return invalid(fmt.Sprintf("malformed Palace memory JSON at byte %d", syntaxErr.Offset))
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return invalid("incomplete Palace memory JSON")
	}
	return &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace memory arguments are invalid", Cause: err}
}

func validateQuery(p *request) error {
	if p.Archive == "" {
		p.Archive = "active"
	}
	if p.Archive != "active" && p.Archive != "archived" && p.Archive != "all" {
		return invalid("archive must be active, archived, or all")
	}
	if err := boundedText("text", p.Text, 1024, false); err != nil {
		return err
	}
	if p.Offset != nil && *p.Offset < 0 {
		return invalid("offset must be nonnegative")
	}
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return invalid("limit must be between 1 and 100")
	}
	return nil
}

// validateMutation: command_id and expected_updated_at are optional. Without
// a command_id one is minted; without expected_updated_at an update writes the
// entry as it is now (project lead, 2026-10-27: remove the checks).
func validateMutation(p *request) error {
	if p.CommandID == "" {
		p.CommandID = "palace-" + string(seam.NewOpaqueID())
	}
	if err := boundedText("command_id", p.CommandID, 128, true); err != nil {
		return err
	}
	if p.Action == "delete" && *p.MemoryID <= 0 {
		return invalid("memory_id must be positive for delete")
	}
	if p.Action == "save" && *p.MemoryID < 0 {
		return invalid("memory_id must be nonnegative for save; omit it or use 0 to create")
	}
	if *p.MemoryID == 0 {
		p.ExpectedUpdated = "" // a version means nothing for a new entry
	}
	if err := boundedText("expected_updated_at", p.ExpectedUpdated, 128, false); err != nil {
		return err
	}
	if p.Action == "delete" {
		return nil
	}
	if err := validateContent(p); err != nil {
		return err
	}
	if err := boundedText("memory.subject", p.Memory.Subject, 1024, false); err != nil {
		return err
	}
	if err := boundedText("memory.memory_type", p.Memory.MemoryType, 128, false); err != nil {
		return err
	}
	if err := boundedList("memory.keywords", p.Memory.Keywords); err != nil {
		return err
	}
	return boundedList("memory.tags", p.Memory.Tags)
}

func validateRange(p *request) error {
	offset, max := 0, 65536
	if p.OffsetBytes != nil {
		offset = *p.OffsetBytes
	}
	if p.MaxBytes != nil {
		max = *p.MaxBytes
	}
	if offset < 0 {
		return invalid("offset_bytes must be nonnegative")
	}
	if max < 1 || max > 65536 {
		return invalid("max_bytes must be between 1 and 65536")
	}
	return nil
}

func (p request) Query() seam.PalaceMemoryQuery {
	offset, limit := 0, 50
	if p.Offset != nil {
		offset = *p.Offset
	}
	if p.Limit != nil {
		limit = *p.Limit
	}
	return seam.PalaceMemoryQuery{Database: p.Database, Text: p.Text, Archive: seam.PalaceArchive(p.Archive), Offset: offset, Limit: limit}
}

func (p request) Mutation() seam.PalaceMemoryMutation {
	id := int64(0)
	if p.MemoryID != nil {
		id = *p.MemoryID
	}
	return seam.PalaceMemoryMutation{CommandID: p.CommandID, Database: p.Database, Action: seam.PalaceMemoryAction(p.Action),
		ExpectedUpdatedAt: p.ExpectedUpdated, Memory: p.Memory.canonical(id),
		KeepContent: id > 0 && p.Memory.Content == nil, KeepKeywords: id > 0 && p.Memory.Keywords == nil,
		KeepTags: id > 0 && p.Memory.Tags == nil, KeepFoundational: id > 0 && p.Memory.Foundational == nil}
}

func (p request) Range() (int, int) {
	offset, max := 0, 65536
	if p.OffsetBytes != nil {
		offset = *p.OffsetBytes
	}
	if p.MaxBytes != nil {
		max = *p.MaxBytes
	}
	return offset, max
}
