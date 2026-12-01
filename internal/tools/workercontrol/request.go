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
	if _, present := fields["action"]; !present {
		for field := range fields {
			if strings.EqualFold(field, "action") {
				return p, errors.New(`worker_control field "` + field + `" has incorrect casing; use action`)
			}
		}
	}
	if err := json.Unmarshal(fields["action"], &action); err != nil {
		return p, errors.New("invalid worker_control arguments")
	}
	for _, key := range []string{"target", "waiter"} {
		for field := range fields {
			if strings.EqualFold(field, key) {
				return p, errors.New("worker_control no longer takes " + key + ": pass operation_id (detach also job_id or waiter_id)")
			}
		}
	}
	used := workerActionFields(action)
	filtered := make(map[string]json.RawMessage, len(fields))
	var ignored []string
	for key, value := range fields {
		if key != strings.ToLower(key) {
			return p, errors.New(`worker_control field "` + key + `" has incorrect casing; use ` + strings.ToLower(key))
		}
		if used[key] {
			filtered[key] = value
			continue
		}
		if harmlessUnusedField(key) {
			ignored = append(ignored, key)
			continue
		}
		if reason := controlSelectorRefusal(action, key); reason != "" {
			return p, errors.New(reason)
		}
		return p, errors.New("worker_control field is not valid for " + action + ": " + key)
	}
	fields = filtered
	if len(ignored) > 0 {
		sort.Strings(ignored)
		slog.Debug("worker_control ignored unused arguments", "module", "worker_control", "action", action, "ignored_fields", ignored, "cause", "field_not_used_by_action")
	}
	decodeRaw, err := json.Marshal(filtered)
	if err != nil {
		return p, errors.New("invalid worker_control arguments")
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
			return p, errors.New("worker_control field is not valid for " + p.Action + ": " + key)
		}
	}
	for key := range fields {
		if !allowed[key] {
			return p, errors.New("worker_control field is not valid for " + p.Action + ": " + key)
		}
	}
	return p, nil
}

func workerActionFields(action string) map[string]bool {
	fields := map[string]bool{"action": true}
	add := func(names ...string) {
		for _, name := range names {
			fields[name] = true
		}
	}
	switch action {
	case "query":
		add("operation_id")
	case "read":
		add("command_id")
	case "history":
		add("operation_id", "usage_attempt_id", "limit")
	case "stop":
		add("operation_id")
	case "steer":
		add("operation_id", "text", "mode")
	case "detach":
		add("operation_id", "job_id", "waiter_id")
	}
	return fields
}

func harmlessUnusedField(field string) bool {
	switch field {
	case "text", "detail", "limit", "before_sequence", "decision", "title", "intent", "reason":
		return true
	default:
		return false
	}
}

func controlSelectorRefusal(action, field string) string {
	switch field {
	case "job_id":
		if action != "detach" {
			return "worker_control job_id selects a job waiter and is not valid for " + action + ": use detach"
		}
	case "waiter_id":
		if action != "detach" {
			return "worker_control waiter_id selects a waiter and is not valid for " + action + ": use detach"
		}
	case "usage_attempt_id":
		if action != "history" {
			return "worker_control usage_attempt_id narrows history and is not valid for " + action + ": use history"
		}
	case "command_id":
		if action != "read" {
			return "worker_control command_id selects a control receipt and is not valid for " + action + ": use read"
		}
	case "operation_id":
		if action == "read" {
			return "worker_control operation_id selects a worker operation and is not valid for read: use query, history, stop, steer or detach"
		}
	case "mode":
		if action != "steer" {
			return "worker_control mode selects steer delivery and is not valid for " + action + ": use steer"
		}
	case "job_attempt_id":
		return "worker_control job_attempt_id selects a job attempt but is not accepted: use jobs status/output; detach takes job_id or waiter_id"
	case "attempt_id", "current_attempt_id":
		return "worker_control " + field + " selects a task attempt: use DAG expected_attempt_id with cancel, retry, accept_anyway, retry_at, cancel_task or rule_hold"
	case "version", "expected_version", "revision", "run_revision", "task_revision":
		return "worker_control " + field + " selects a version that this action does not accept: use query for the current worker operation"
	case "route_model", "route_model_id", "route_id", "pool_id", "route_instance_id", "route_generation", "route_type_id", "credential_reference_id", "credential_generation", "configuration_revision", "billing_lane_id", "vendor_model_id", "account_id", "execution_mode":
		return "worker_control " + field + " selects a model route or billing lane; worker_control does not change model routing"
	}
	return ""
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
