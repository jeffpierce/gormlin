package palacesemantic

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type request struct {
	Action            string  `json:"action"`
	Database          string  `json:"database"`
	Text              *string `json:"text"`
	Archive           *string `json:"archive"`
	Limit             *int    `json:"limit"`
	CommandID         *string `json:"command_id"`
	MemoryID          *int64  `json:"memory_id"`
	ExpectedUpdatedAt *string `json:"expected_updated_at"`
}

func decode(raw json.RawMessage) (request, error) {
	if len(raw) > 64<<10 {
		return request{}, invalid("Palace semantic arguments exceed the request bound")
	}
	var p request
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return request{}, invalid("Palace semantic arguments are invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return request{}, invalid("trailing Palace semantic arguments")
	}
	if p.Action != "embed" && p.Action != "search" {
		return request{}, invalid("action must be embed or search")
	}
	if (p.Database != "" && strings.TrimSpace(p.Database) == "") || !utf8.ValidString(p.Database) || len([]byte(p.Database)) > 256 {
		return request{}, invalid("database must be a nonblank UTF-8 name")
	}
	if p.Action == "embed" {
		if p.Text != nil || p.Archive != nil || p.Limit != nil || p.MemoryID == nil || p.CommandID == nil || p.ExpectedUpdatedAt == nil {
			return request{}, invalid("embed requires only command_id, database, memory_id, and expected_updated_at")
		}
		if strings.TrimSpace(*p.CommandID) == "" || len([]byte(*p.CommandID)) > 128 || !utf8.ValidString(*p.CommandID) {
			return request{}, invalid("command_id must be a nonblank UTF-8 value up to 128 bytes")
		}
		if *p.MemoryID <= 0 || strings.TrimSpace(*p.ExpectedUpdatedAt) == "" || len([]byte(*p.ExpectedUpdatedAt)) > 128 || !utf8.ValidString(*p.ExpectedUpdatedAt) {
			return request{}, invalid("embed memory_id and expected_updated_at are invalid")
		}
		return p, nil
	}
	if p.CommandID != nil || p.MemoryID != nil || p.ExpectedUpdatedAt != nil || p.Text == nil {
		return request{}, invalid("search requires database and text, with optional archive and limit")
	}
	if !utf8.ValidString(*p.Text) || len([]byte(*p.Text)) == 0 || len([]byte(*p.Text)) > 4096 || strings.TrimSpace(*p.Text) == "" {
		return request{}, invalid("text must be nonblank UTF-8 up to 4096 bytes")
	}
	archive := "active"
	if p.Archive != nil {
		archive = *p.Archive
	}
	if archive != "active" && archive != "archived" && archive != "all" {
		return request{}, invalid("archive must be active, archived, or all")
	}
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return request{}, invalid("limit must be between 1 and 100")
	}
	return p, nil
}

func (p request) embed() seam.PalaceEmbedRequest {
	return seam.PalaceEmbedRequest{CommandID: *p.CommandID, Database: p.Database, MemoryID: *p.MemoryID, ExpectedUpdatedAt: *p.ExpectedUpdatedAt}
}

func (p request) search() seam.PalaceSemanticQuery {
	archive, limit := "active", 20
	if p.Archive != nil {
		archive = *p.Archive
	}
	if p.Limit != nil {
		limit = *p.Limit
	}
	return seam.PalaceSemanticQuery{Database: p.Database, Text: *p.Text, Archive: seam.PalaceArchive(archive), Limit: limit}
}

func invalid(message string) error {
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message}
}
