package dag

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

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
	d := json.NewDecoder(bytes.NewReader(raw))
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
	case "cancel", "retry", "accept_anyway", "retry_at", "cancel_task", "task_note":
		allowed["run_id"], allowed["task_id"], allowed["expected_attempt_id"] = true, true, true
		if p.Action == "retry" || p.Action == "accept_anyway" || p.Action == "retry_at" || p.Action == "cancel_task" || p.Action == "task_note" {
			allowed["text"] = true // the ruling's reason; optional, cut at 4096 bytes
		}
		if p.Action == "task_note" && p.Text == "" {
			return p, errors.New("Jobs system task_note requires text")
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
		allowed["text"] = true
		if p.Text == "" {
			return p, errors.New("Jobs system " + p.Action + " requires text")
		}
	case "log_verdict":
		allowed["text"], allowed["decision"] = true, true
		if p.Decision != "accept" && p.Decision != "reject" || p.Decision == "reject" && p.Text == "" {
			return p, errors.New("Jobs system log_verdict requires decision accept or reject, and text (the reasons) for a reject")
		}
	default:
		return p, errors.New("Jobs system action must be spec_submit, status, cancel, retry, stop_run, accept_anyway, retry_at, cancel_task, task_note, rule_hold, log_completed, log_suggested, log_verdict, merge_conflict_read, merge_conflict_refresh or merge_conflict_resolve")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return p, errors.New("Jobs system arguments must be an object")
	}
	for field := range fields {
		if !allowed[field] {
			return p, errors.New("Jobs system field is not valid for " + p.Action + ": " + field)
		}
	}
	return p, nil
}
