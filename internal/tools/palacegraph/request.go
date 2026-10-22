package palacegraph

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type request struct {
	Action    string `json:"action"`
	Database  string `json:"database"`
	MemoryID  int64  `json:"memory_id"`
	Direction string `json:"direction"`
	Offset    int    `json:"offset"`
	Limit     int    `json:"limit"`
}

type mutationRequest struct {
	Action           string   `json:"action"`
	CommandID        string   `json:"command_id"`
	Database         string   `json:"database"`
	SourceID         int64    `json:"source_id"`
	TargetID         int64    `json:"target_id"`
	RelationType     string   `json:"relation_type"`
	ExpectedRevision *uint64  `json:"expected_revision"`
	Strength         *float64 `json:"strength,omitempty"`
	Bidirectional    bool     `json:"bidirectional"`
}

const maxArguments = 16 << 10

func decode(raw []byte) (request, error) {
	if len(raw) > maxArguments {
		return request{}, invalid("Palace graph arguments exceed the request bound")
	}
	var p request
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return request{}, invalid("Palace graph arguments are invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return request{}, invalid("trailing Palace graph arguments")
	}
	if p.Action != "query" || (p.Database != "" && p.Database != strings.TrimSpace(p.Database)) {
		return request{}, invalid("query requires an action and a valid database")
	}
	if p.MemoryID <= 0 {
		return request{}, invalid("query requires a positive memory_id")
	}
	if p.Direction == "" {
		p.Direction = "both"
	}
	if p.Direction != "outgoing" && p.Direction != "incoming" && p.Direction != "both" {
		return request{}, invalid("direction must be outgoing, incoming, or both")
	}
	if p.Offset < 0 || p.Limit < 0 || p.Limit > 100 {
		return request{}, invalid("offset cannot be negative and limit must be between 0 and 100")
	}
	if p.Limit == 0 {
		p.Limit = 25
	}
	return p, nil
}

func (p request) query() seam.PalaceGraphQuery {
	return seam.PalaceGraphQuery{Database: p.Database, MemoryID: p.MemoryID, Direction: p.Direction, Offset: p.Offset, Limit: p.Limit}
}

func decodeMutation(raw []byte) (mutationRequest, error) {
	if len(raw) > 16<<10 {
		return mutationRequest{}, invalid("Palace graph arguments exceed the request bound")
	}
	var p mutationRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return mutationRequest{}, invalid("Palace graph mutation arguments are invalid")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return mutationRequest{}, invalid("trailing Palace graph mutation arguments")
	}
	if p.Action != "link" && p.Action != "unlink" {
		return mutationRequest{}, invalid("action must be link or unlink")
	}
	if strings.TrimSpace(p.CommandID) == "" || len([]byte(p.CommandID)) > 128 || !utf8.ValidString(p.CommandID) {
		return mutationRequest{}, invalid("mutation requires a bounded command_id")
	}
	if p.Database != "" && p.Database != strings.TrimSpace(p.Database) {
		return mutationRequest{}, invalid("mutation database must not contain surrounding whitespace")
	}
	if p.SourceID <= 0 || p.TargetID <= 0 || strings.TrimSpace(p.RelationType) == "" || len([]byte(p.RelationType)) > 256 || !utf8.ValidString(p.RelationType) {
		return mutationRequest{}, invalid("mutation requires positive IDs and a bounded relation_type")
	}
	if p.ExpectedRevision == nil {
		return mutationRequest{}, invalid("mutation requires expected_revision")
	}
	if p.Action == "link" {
		if p.Strength == nil || math.IsNaN(*p.Strength) || math.IsInf(*p.Strength, 0) || *p.Strength < 0 {
			return mutationRequest{}, invalid("link requires finite nonnegative strength")
		}
	} else {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return mutationRequest{}, invalid("Palace graph mutation arguments are invalid")
		}
		if _, supplied := fields["strength"]; supplied {
			return mutationRequest{}, invalid("unlink does not accept strength")
		}
	}
	return p, nil
}

func (p mutationRequest) mutation() seam.PalaceGraphMutation {
	return seam.PalaceGraphMutation{CommandID: p.CommandID, Database: p.Database, Action: p.Action, SourceID: p.SourceID, TargetID: p.TargetID, RelationType: p.RelationType, ExpectedRevision: p.ExpectedRevision, Strength: p.Strength, Bidirectional: p.Bidirectional}
}

func invalid(message string) error {
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message}
}
