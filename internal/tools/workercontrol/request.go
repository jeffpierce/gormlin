package workercontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type request struct {
	Mode           string        `json:"mode"`
	Action         string        `json:"action"`
	OperationID    seam.OpaqueID `json:"operation_id"`
	UsageAttemptID seam.OpaqueID `json:"usage_attempt_id"`
	JobID          seam.OpaqueID `json:"job_id"`
	WaiterID       seam.OpaqueID `json:"waiter_id"`
	Text           string        `json:"text"`
	CommandID      seam.OpaqueID `json:"command_id"`
	Limit          *int          `json:"limit"`
}

func decode(raw []byte) (request, error) {
	var p request
	if len(raw) > 1<<20 || !utf8.Valid(raw) {
		return p, errors.New("worker_control arguments exceed 1 MiB or contain invalid UTF-8")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return p, errors.New("worker_control arguments must be an object")
	}
	var action string
	if err := json.Unmarshal(fields["action"], &action); err != nil {
		return p, errors.New("invalid worker_control arguments")
	}
	decodeRaw := raw
	if action == "stop" || action == "steer" || action == "detach" {
		used := map[string]bool{"action": true, "operation_id": true}
		switch action {
		case "steer":
			used["text"], used["mode"] = true, true
		case "detach":
			used["job_id"], used["waiter_id"] = true, true
		}
		filtered := make(map[string]json.RawMessage, len(fields))
		var ignored []string
		for key, value := range fields {
			if used[key] {
				filtered[key] = value
			} else {
				ignored = append(ignored, key)
			}
		}
		fields = filtered
		if len(ignored) > 0 {
			sort.Strings(ignored)
			slog.Debug("worker_control ignored unused arguments", "module", "worker_control", "action", action, "ignored_fields", ignored, "cause", "field_not_used_by_action")
		}
		var err error
		decodeRaw, err = json.Marshal(filtered)
		if err != nil {
			return p, errors.New("invalid worker_control arguments")
		}
	} else {
		for _, key := range []string{"target", "waiter"} {
			if _, present := fields[key]; present {
				return p, errors.New("worker_control no longer takes " + key + ": pass operation_id (detach also job_id or waiter_id)")
			}
		}
	}
	d := json.NewDecoder(bytes.NewReader(decodeRaw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(&struct{}{}) != io.EOF {
		return p, errors.New("invalid worker_control arguments")
	}
	allowed := map[string]bool{"action": true}
	switch p.Action {
	case "query":
		allowed["operation_id"] = true
		if strings.TrimSpace(string(p.OperationID)) == "" {
			return p, errors.New("query requires operation_id")
		}
	case "read":
		allowed["command_id"] = true
		if strings.TrimSpace(string(p.CommandID)) == "" {
			return p, errors.New("read requires command_id")
		}
	case "history":
		allowed["operation_id"], allowed["usage_attempt_id"], allowed["limit"] = true, true, true
		if strings.TrimSpace(string(p.OperationID)) == "" {
			return p, errors.New("history requires operation_id")
		}
		if _, present := fields["limit"]; present && (p.Limit == nil || *p.Limit < 1 || *p.Limit > seam.LiveControlMaxHistory) {
			return p, errors.New("history limit must be between 1 and 128")
		}
	case "stop", "steer", "detach":
		allowed["operation_id"] = true
		if strings.TrimSpace(string(p.OperationID)) == "" {
			return p, errors.New(p.Action + " requires operation_id")
		}
		if p.Action == "steer" {
			allowed["mode"] = true
			if p.Mode != "" && p.Mode != "graceful" && p.Mode != "forceful" {
				return p, errors.New("steer mode must be graceful or forceful")
			}
			allowed["text"] = true
			if strings.TrimSpace(p.Text) == "" || !utf8.ValidString(p.Text) {
				return p, errors.New("steer text must be nonblank UTF-8")
			}
		}
		if p.Action == "detach" {
			allowed["job_id"], allowed["waiter_id"] = true, true
			if strings.TrimSpace(string(p.JobID)) == "" && strings.TrimSpace(string(p.WaiterID)) == "" {
				return p, errors.New("detach requires job_id (the exec result's job_id) or waiter_id")
			}
		}
	default:
		return p, errors.New("unknown worker_control action")
	}
	for _, key := range []string{"operation_id", "usage_attempt_id", "job_id", "waiter_id", "text", "command_id", "limit", "mode"} {
		if _, present := fields[key]; present && !allowed[key] {
			return p, disallowedFieldError(key)
		}
	}
	for key := range fields {
		if !allowed[key] {
			return p, errors.New("worker_control field is not allowed for this action")
		}
	}
	return p, nil
}

func disallowedFieldError(key string) error {
	switch key {
	case "operation_id":
		return errors.New("worker_control operation_id is not allowed for read")
	case "usage_attempt_id":
		return errors.New("worker_control usage_attempt_id is only allowed for history")
	case "job_id", "waiter_id":
		return errors.New("worker_control job_id and waiter_id are only allowed for detach")
	case "text":
		return errors.New("worker_control text is only allowed for steer")
	case "command_id":
		return errors.New("worker_control command_id is only allowed for read")
	case "limit":
		return errors.New("worker_control limit is only allowed for history")
	default:
		return errors.New("worker_control field is not allowed for this action")
	}
}

func actorFrom(ctx context.Context, call tools.ToolCall) (seam.LiveControlActor, error) {
	execution := tools.ExecutionContextFrom(ctx)
	if execution.OperationID == "" || execution.ToolCallID == "" || execution.ToolCallID != call.ID || execution.StandingAgentID == "" || execution.ConfigRevision.IsZero() || execution.AcceptedOrigin == nil {
		return seam.LiveControlActor{}, errors.New("accepted worker_control caller provenance is missing")
	}
	origin := *execution.AcceptedOrigin
	var principal seam.OpaqueID
	switch origin.Kind {
	case "local-gui":
		if origin.Work != nil {
			return seam.LiveControlActor{}, errors.New("worker_control origin is inconsistent")
		}
		principal = origin.Endpoint.PrincipalID
	case "work":
		if origin.Work == nil {
			return seam.LiveControlActor{}, errors.New("accepted worker_control work origin is missing")
		}
		work := *origin.Work
		origin.Work = &work
		principal = work.Producer.PrincipalID
	default:
		return seam.LiveControlActor{}, errors.New("worker_control requires accepted local-gui or work origin")
	}
	// Endpoint stays nil: this is an AI actor, requiring durable accepted-operation
	// qualification by the service, not the GUI endpoint authorization branch.
	return seam.LiveControlActor{PrincipalID: principal, OperationID: execution.OperationID,
		ToolCallID: execution.ToolCallID, StandingAgentID: execution.StandingAgentID,
		ConfigRevision: execution.ConfigRevision, Origin: origin}, nil
}

// commandID is fresh for every control, so two controls in one tool call, or a
// Stop after a Stop, never collide on identity.
func commandID() seam.OpaqueID { return seam.NewOpaqueID() }
