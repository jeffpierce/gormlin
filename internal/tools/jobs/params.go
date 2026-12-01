package jobs

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type params struct {
	Action string `json:"action"`
	seam.JobTarget
	Cursor     json.RawMessage                `json:"cursor"`
	Limit      *int                           `json:"limit"`
	MaxBytes   *int                           `json:"max_bytes"`
	ResultID   seam.OpaqueID                  `json:"result_id"`
	Choice     seam.JobResultResolutionChoice `json:"choice"`
	listCursor string
	byteCursor int64
}

func invalid(message string) error { return &Error{seam.CodeJobInvalid, message} }

func decode(raw json.RawMessage) (params, error) {
	var p params
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return p, invalid("jobs arguments must be an object")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return p, invalid("jobs argument fields or types are invalid")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return p, invalid("jobs arguments contain trailing data")
	}
	allowed := map[string]bool{"action": true}
	switch p.Action {
	case "list":
		allowed["limit"], allowed["cursor"] = true, true
	case "status":
		allowed["job_id"], allowed["job_attempt_id"] = true, true
	case "output":
		allowed["job_id"], allowed["job_attempt_id"], allowed["cursor"], allowed["max_bytes"] = true, true, true, true
	case "cancel":
		allowed["job_id"], allowed["job_attempt_id"] = true, true
	case "archive", "unarchive", "delete", "archived_review":
		allowed["job_id"] = true
	case "archived":
		allowed["limit"], allowed["cursor"] = true, true
	case "held_results":
	case "held_result_resolve":
		allowed["result_id"], allowed["choice"] = true, true
	default:
		return p, invalid("jobs action must be list, status, output, cancel, archive, unarchive, delete, archived, archived_review, held_results or held_result_resolve")
	}
	for name, raw := range fields {
		if !allowed[name] || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return p, invalid("jobs argument is not valid for this action")
		}
	}
	if isFileAction(p.Action) {
		if p.Action != "archived" && p.JobID == "" {
			return p, invalid("job_id is required")
		}
	} else if p.Action == "cancel" {
		// A stop names the job alone; the host resolves its current attempt.
		if p.JobID == "" {
			return p, invalid("job_id is required")
		}
	} else if p.Action == "held_result_resolve" {
		if p.ResultID == "" || (p.Choice != seam.JobResultChoiceDeliver && p.Choice != seam.JobResultChoiceDismiss) {
			return p, invalid("held_result_resolve requires result_id and choice deliver or dismiss")
		}
	} else if p.Action != "list" && p.Action != "held_results" && (p.JobID == "" || p.JobAttemptID == "") {
		return p, invalid("both job_id and job_attempt_id are required")
	}
	if p.Limit != nil && (*p.Limit < 1 || *p.Limit > 100) {
		return p, invalid("list limit must be between 1 and 100")
	}
	if p.MaxBytes != nil && (*p.MaxBytes < 1 || *p.MaxBytes > seam.JobOutputQueryBytes) {
		return p, invalid("output max_bytes must be between 1 and 65536")
	}
	if len(p.Cursor) != 0 {
		switch p.Action {
		case "list", "archived":
			if err := json.Unmarshal(p.Cursor, &p.listCursor); err != nil {
				return p, invalid("list cursor must be the opaque string from next_cursor")
			}
		case "output":
			if err := json.Unmarshal(p.Cursor, &p.byteCursor); err != nil || p.byteCursor < 0 {
				return p, invalid("output cursor must be a nonnegative integer byte offset")
			}
		}
	}
	return p, nil
}
