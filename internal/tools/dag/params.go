package dag

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type task struct {
	Key             string                 `json:"key"`
	Title           string                 `json:"title"`
	StandingAgentID seam.OpaqueID          `json:"standing_agent_id"`
	BindingID       seam.OpaqueID          `json:"model_binding_id"`
	RouteModel      *seam.RouteModelIntent `json:"route_model"`
	Instructions    string                 `json:"instructions"`
	DependsOn       []string               `json:"depends_on"`
	Effort          string                 `json:"effort"`
	Reviews         string                 `json:"reviews"`
}

type params struct {
	Action string        `json:"action"`
	Title  string        `json:"title"`
	Tasks  []task        `json:"tasks"`
	RunID  seam.OpaqueID `json:"run_id"`
	TaskID seam.OpaqueID `json:"task_id"`
	HoldID string        `json:"hold_id"`
	Into   string        `json:"into_commit"`
	Tip    string        `json:"predecessor_tip"`
	Commit string        `json:"resolution_commit"`
	// Old habit, tolerated and not in the schema: a control acts on the current attempt, so an expected
	// attempt id is only a hint (the host logs when it differs).
	ExpectedAttemptID seam.OpaqueID `json:"expected_attempt_id"`
	BeforeSequence    int64         `json:"before_sequence"`
	Limit             int           `json:"limit"`
	Text              string        `json:"text"`
	Decision          string        `json:"decision"`
	RetryChoice       string        `json:"retry_choice"`
	Detail            bool          `json:"detail"`
}

func decode(raw []byte) (params, error) {
	var p params
	if len(raw) > 1<<20 {
		return p, errors.New("Jobs system arguments exceed 1 MiB")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return p, errors.New("Jobs system arguments must be an object")
	}
	var action string
	if _, present := fields["action"]; !present {
		for field := range fields {
			if strings.EqualFold(field, "action") {
				return p, errors.New(`Jobs system field "` + field + `" has incorrect casing; use action`)
			}
		}
		return p, errors.New("Jobs system action is required; must be spec_submit, status, cancel, retry, stop_run, accept_anyway, retry_at, cancel_task, rule_hold, log_completed, log_suggested, log_verdict, merge_conflict_read, merge_conflict_refresh or merge_conflict_resolve")
	}
	if err := json.Unmarshal(fields["action"], &action); err != nil {
		return p, errors.New("invalid Jobs system arguments: action must be a string; must be spec_submit, status, cancel, retry, stop_run, accept_anyway, retry_at, cancel_task, rule_hold, log_completed, log_suggested, log_verdict, merge_conflict_read, merge_conflict_refresh or merge_conflict_resolve")
	}
	decodeRaw := raw
	if action != "spec_submit" {
		used := dagActionFields(action)
		for field := range fields {
			if field != strings.ToLower(field) {
				return p, errors.New(`Jobs system field "` + field + `" has incorrect casing; use ` + strings.ToLower(field))
			}
			if !used[field] {
				if isHarmlessUnusedDAGField(field) {
					continue
				}
				if reason := dagActionSelectorRefusal(action, field); reason != "" {
					return p, errors.New(reason)
				}
				return p, errors.New("Jobs system field is not valid for " + action + ": " + field)
			}
		}
		filtered := make(map[string]json.RawMessage, len(fields))
		var ignored []string
		for field, value := range fields {
			if used[field] {
				filtered[field] = value
			} else if isHarmlessUnusedDAGField(field) {
				ignored = append(ignored, field)
			}
		}
		fields = filtered
		if len(ignored) > 0 {
			sort.Strings(ignored)
			slog.Debug("DAG tool ignored unused arguments", "module", "dag", "action", action, "ignored_fields", ignored, "cause", "field_not_used_by_action")
		}
		var err error
		decodeRaw, err = json.Marshal(filtered)
		if err != nil {
			return p, errors.New("invalid Jobs system arguments")
		}
	}
	d := json.NewDecoder(bytes.NewReader(decodeRaw))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, errors.New("invalid Jobs system arguments: " + err.Error())
	}
	if d.Decode(&struct{}{}) != io.EOF {
		return p, errors.New("trailing Jobs system arguments")
	}
	allowed := map[string]bool{"action": true}
	switch p.Action {
	case "spec_submit":
		allowed["title"], allowed["tasks"] = true, true
		if p.Title == "" || len(p.Tasks) == 0 {
			return p, errors.New("Jobs system spec_submit requires title and tasks")
		}
	case "status":
		allowed["run_id"], allowed["limit"], allowed["before_sequence"], allowed["detail"] = true, true, true, true
	case "cancel", "retry", "accept_anyway", "retry_at", "cancel_task":
		allowed["run_id"], allowed["task_id"], allowed["expected_attempt_id"] = true, true, true
		if p.Action == "accept_anyway" || p.Action == "retry_at" || p.Action == "cancel_task" {
			allowed["text"] = true // the ruling's reason; optional, cut at 4096 bytes
		}
		if p.Action == "retry_at" {
			allowed["retry_choice"] = true
			if p.RetryChoice == "" {
				return p, errors.New("Jobs system retry_at requires retry_choice from the task's review_hold.retry_choices in status")
			}
		}
		if p.RunID == "" || p.TaskID == "" {
			return p, errors.New("Jobs system task control requires run_id and task_id from status")
		}
	case "merge_conflict_read", "merge_conflict_refresh", "merge_conflict_resolve":
		allowed["run_id"], allowed["task_id"], allowed["hold_id"] = true, true, true
		if p.RunID == "" || p.TaskID == "" || p.HoldID == "" {
			return p, errors.New("Jobs merge conflict actions require run_id, task_id and hold_id from the owner notice")
		}
		if p.Action == "merge_conflict_resolve" {
			allowed["into_commit"], allowed["predecessor_tip"], allowed["resolution_commit"] = true, true, true
			if p.Into == "" || p.Tip == "" || p.Commit == "" {
				return p, errors.New("merge_conflict_resolve requires into_commit, predecessor_tip and resolution_commit")
			}
		}
	case "rule_hold":
		allowed["run_id"], allowed["task_id"], allowed["expected_attempt_id"], allowed["text"] = true, true, true, true
		if p.RunID == "" || p.TaskID == "" {
			return p, errors.New("Jobs system rule_hold requires run_id and task_id from status holds; text is the answer the worker receives")
		}
	case "stop_run":
		allowed["run_id"] = true
		if p.RunID == "" {
			return p, errors.New("Jobs system stop_run requires run_id")
		}
	case "log_completed", "log_suggested":
		allowed["text"], allowed["run_id"] = true, true // the handler verifies any supplied run_id
		if p.Text == "" {
			return p, errors.New("Jobs system " + p.Action + " requires text")
		}
	case "log_verdict":
		allowed["text"], allowed["decision"], allowed["run_id"] = true, true, true // the handler verifies any supplied run_id
		if p.Decision != "accept" && p.Decision != "reject" || p.Decision == "reject" && p.Text == "" {
			return p, errors.New("Jobs system log_verdict requires decision accept or reject, and text (the reasons) for a reject")
		}
	default:
		return p, errors.New("Jobs system action must be spec_submit, status, cancel, retry, stop_run, accept_anyway, retry_at, cancel_task, rule_hold, log_completed, log_suggested, log_verdict, merge_conflict_read, merge_conflict_refresh or merge_conflict_resolve")
	}
	for field := range fields {
		if !allowed[field] {
			return p, errors.New("Jobs system field is not valid for " + p.Action + ": " + field)
		}
	}
	return p, nil
}

func dagActionSelectorRefusal(action, field string) string {
	switch field {
	case "task_id":
		return "task_id narrows the target to one task: use cancel, retry, accept_anyway, retry_at, cancel_task, rule_hold or a merge_conflict action"
	case "expected_attempt_id":
		return "expected_attempt_id scopes the task attempt: use cancel, retry, accept_anyway, retry_at, cancel_task or rule_hold"
	case "attempt_id", "current_attempt_id":
		return field + " selects a task attempt but is not a request field: use expected_attempt_id with cancel, retry, accept_anyway, retry_at, cancel_task or rule_hold"
	case "hold_id":
		return "hold_id scopes a merge-conflict decision: use merge_conflict_read, merge_conflict_refresh or merge_conflict_resolve"
	case "retry_choice":
		return "retry_choice selects a retry route: use retry_at"
	case "operation_id":
		return "operation_id selects a worker operation: use worker_control query, stop, steer or detach"
	case "command_id":
		return "command_id selects a worker-control receipt: use worker_control read"
	case "job_id", "job_attempt_id":
		return field + " selects a command job or attempt: use jobs status/output, or worker_control detach by job_id"
	case "waiter_id":
		return "waiter_id selects one command waiter: use worker_control detach"
	case "usage_attempt_id":
		return "usage_attempt_id selects worker-control history: use worker_control history"
	case "version", "expected_version", "revision", "run_revision", "task_revision":
		return field + " selects a Jobs revision, but no DAG action accepts version selectors: refresh with status and use the selected action's supported run/task/hold fields"
	case "route_model", "route_model_id", "route_id", "pool_id", "route_instance_id", "route_generation", "route_type_id", "credential_reference_id", "credential_generation", "configuration_revision", "billing_lane_id", "vendor_model_id", "account_id", "execution_mode":
		return field + " selects a route or billing lane: use spec_submit, or retry_at with retry_choice"
	default:
		return ""
	}
}

func isHarmlessUnusedDAGField(field string) bool {
	switch field {
	case "text", "detail", "limit", "before_sequence", "decision", "title", "intent", "reason":
		return true
	default:
		return false
	}
}

func dagActionFields(action string) map[string]bool {
	fields := map[string]bool{"action": true}
	add := func(names ...string) {
		for _, name := range names {
			fields[name] = true
		}
	}
	switch action {
	case "status":
		add("run_id", "limit", "before_sequence", "detail")
	case "cancel", "retry":
		add("run_id", "task_id", "expected_attempt_id")
	case "accept_anyway", "retry_at", "cancel_task":
		add("run_id", "task_id", "expected_attempt_id", "text")
		if action == "retry_at" {
			add("retry_choice")
		}
	case "merge_conflict_read", "merge_conflict_refresh":
		add("run_id", "task_id", "hold_id")
	case "merge_conflict_resolve":
		add("run_id", "task_id", "hold_id", "into_commit", "predecessor_tip", "resolution_commit")
	case "rule_hold":
		add("run_id", "task_id", "expected_attempt_id", "text")
	case "stop_run":
		add("run_id")
	case "log_completed", "log_suggested":
		add("text", "run_id")
	case "log_verdict":
		add("text", "decision", "run_id")
	}
	return fields
}
