package mcpcatalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// Risk classes a reviewed row can carry.
const (
	RiskRead        = "read"
	RiskWrite       = "write"
	RiskDestructive = "destructive"
)

// ReviewRow is one reviewed remote tool: the exact wire name, never an alias.
type ReviewRow struct {
	Server  string `json:"server"`
	Tool    string `json:"tool"`
	Subject string `json:"subject"`
	Risk    string `json:"risk"`
}

// Review is the reviewed-descriptor table loaded from
// contracts/catalog/mcp-remote-reviewed.v1.json.
type Review struct {
	rows map[string]ReviewRow
}

// LoadReview parses the contract. A malformed file, a subject that is not
// exactly mcp.remote.<server>.<tool>, an unknown risk, or a repeated row is an
// error: the table is the safety classification and must not load half-right.
func LoadReview(raw []byte) (*Review, error) {
	var file struct {
		Contract string      `json:"contract"`
		Note     string      `json:"note"`
		Tools    []ReviewRow `json:"tools"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("mcp reviewed contract: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("mcp reviewed contract: trailing data")
	}
	review := &Review{rows: make(map[string]ReviewRow, len(file.Tools))}
	for i, row := range file.Tools {
		if row.Server == "" || row.Tool == "" || row.Subject != "mcp.remote."+row.Server+"."+row.Tool {
			return nil, fmt.Errorf("mcp reviewed contract: row %d subject %q is not mcp.remote.%s.%s", i, row.Subject, row.Server, row.Tool)
		}
		if row.Risk != RiskRead && row.Risk != RiskWrite && row.Risk != RiskDestructive {
			return nil, fmt.Errorf("mcp reviewed contract: row %d (%s) has risk %q", i, row.Subject, row.Risk)
		}
		if _, dup := review.rows[row.Subject]; dup {
			return nil, fmt.Errorf("mcp reviewed contract: %s appears twice", row.Subject)
		}
		review.rows[row.Subject] = row
	}
	return review, nil
}

// Lookup returns the reviewed row for an exact server and tool name.
func (r *Review) Lookup(server, tool string) (ReviewRow, bool) {
	row, ok := r.rows["mcp.remote."+server+"."+tool]
	return row, ok
}

// Len is the number of reviewed rows.
func (r *Review) Len() int { return len(r.rows) }
