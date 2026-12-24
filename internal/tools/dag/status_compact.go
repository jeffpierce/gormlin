package dag

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reportBound caps each worker report and cause in the compact view; detail=true returns them whole.
const reportBound = 800

const compactSchema = "gormlin.dag-status.compact.v1"

// compactStatus is what status returns for a run_id unless detail=true: the run header, one small
// object per task, why the run is held when no hold record explains it, and what a cut-off run needs.
type compactStatus struct {
	Schema       string                 `json:"schema_version"`
	View         string                 `json:"view"`
	Hint         string                 `json:"hint"`
	Run          compactRun             `json:"run"`
	Tasks        []compactTask          `json:"tasks"`
	Blocked      []blockedTask          `json:"blocked,omitempty"`
	Holds        []seam.DAGHoldSnapshot `json:"holds"`
	HoldsHasMore bool                   `json:"holds_has_more"`
}

type compactRun struct {
	RunID         seam.OpaqueID       `json:"run_id"`
	Title         string              `json:"title"`
	State         seam.DAGTaskState   `json:"state"`
	Revision      int64               `json:"revision"`
	StopRequested bool                `json:"stop_requested"`
	Progress      *seam.DAGTaskCounts `json:"progress,omitempty"`
	Why           string              `json:"why,omitempty"`
}

type compactTask struct {
	Key              string             `json:"key"`
	TaskID           seam.OpaqueID      `json:"task_id"`
	State            seam.DAGTaskState  `json:"state"`
	CurrentAttemptID seam.OpaqueID      `json:"current_attempt_id,omitempty"`
	AttemptID        seam.OpaqueID      `json:"attempt_id,omitempty"` // the attempt reported on: current, else latest
	Ordinal          int                `json:"ordinal,omitempty"`
	Attempts         int                `json:"attempts"`
	OperationID      seam.OpaqueID      `json:"operation_id,omitempty"`
	Outcome          string             `json:"outcome,omitempty"`
	Cause            string             `json:"cause,omitempty"`
	Branch           string             `json:"branch,omitempty"`
	Turn             int                `json:"turn,omitempty"`      // the turn the attempt is on, or that ended it
	MaxTurns         int                `json:"max_turns,omitempty"` // the task's cap on an attempt's turns, when set
	Completed        string             `json:"task_complete,omitempty"`
	Suggested        string             `json:"log_suggested,omitempty"`
	ReviewHold       *compactReviewHold `json:"review_hold,omitempty"`
	GatedBy          seam.OpaqueID      `json:"gated_by,omitempty"`
	DependsOn        []string           `json:"depends_on,omitempty"`
}

type compactReviewHold struct {
	Kind         string                `json:"kind"`
	Cause        string                `json:"cause"`
	Summary      string                `json:"summary"`
	Actions      []seam.DAGTaskAction  `json:"actions"`
	RetryChoices []seam.DAGRetryChoice `json:"retry_choices"`
}

// blockedTask says a task cannot start because a task it depends on ended failed, cancelled, held or
// interrupted: the hold-like fact a run in state held may carry with an empty holds list.
type blockedTask struct {
	Key       string        `json:"key"`
	TaskID    seam.OpaqueID `json:"task_id"`
	BlockedBy []blocker     `json:"blocked_by"`
}

type blocker struct {
	Key       string            `json:"key"`
	TaskID    seam.OpaqueID     `json:"task_id"`
	State     seam.DAGTaskState `json:"state"`
	AttemptID seam.OpaqueID     `json:"attempt_id,omitempty"`
	Cause     string            `json:"cause,omitempty"`
	Actions   string            `json:"actions"`
}

func bound(s string) string {
	r := []rune(s)
	if len(r) <= reportBound {
		return s
	}
	return string(r[:reportBound]) + fmt.Sprintf("…[%d more chars; status detail=true returns the full text]", len(r)-reportBound)
}

func compact(snap seam.DAGSnapshot) compactStatus {
	out := compactStatus{Schema: compactSchema, View: "compact", Tasks: []compactTask{}, Holds: snap.Holds, HoldsHasMore: snap.HoldsHasMore,
		Hint: "Compact view. Pass detail=true for instructions, route models, every attempt and the transition log."}
	if out.Holds == nil {
		out.Holds = []seam.DAGHoldSnapshot{}
	}
	run := snap.Run
	if run == nil {
		return out
	}
	out.Run = compactRun{RunID: run.RunID, Title: run.Title, State: run.State, Revision: run.Revision, StopRequested: run.StopRequested, Progress: run.Progress}
	byKey := map[string]seam.DAGTaskSnapshot{}
	for _, t := range run.Tasks {
		byKey[t.Spec.Key] = t
	}
	for _, t := range run.Tasks {
		out.Tasks = append(out.Tasks, compactOne(t))
		if b := blockers(t, byKey); len(b) > 0 {
			out.Blocked = append(out.Blocked, blockedTask{Key: t.Spec.Key, TaskID: t.TaskID, BlockedBy: b})
		}
	}
	out.Run.Why = whyHeld(run, out.Blocked, len(out.Holds))
	return out
}

func compactOne(t seam.DAGTaskSnapshot) compactTask {
	c := compactTask{Key: t.Spec.Key, TaskID: t.TaskID, State: t.State, CurrentAttemptID: t.CurrentAttemptID, Attempts: len(t.Attempts),
		GatedBy: t.GatedBy, DependsOn: t.Spec.DependsOn, Cause: bound(t.Reason)}
	if h := t.ReviewHold; h != nil {
		c.ReviewHold = &compactReviewHold{Kind: h.Kind, Cause: bound(h.Cause), Summary: bound(h.Summary), Actions: h.Actions, RetryChoices: h.RetryChoices}
	}
	if len(t.Attempts) == 0 {
		return c
	}
	a := t.Attempts[len(t.Attempts)-1]
	for _, cand := range t.Attempts {
		if cand.AttemptID == t.CurrentAttemptID {
			a = cand
		}
	}
	c.AttemptID, c.Ordinal, c.OperationID, c.Outcome = a.AttemptID, a.Ordinal, a.OperationID, string(a.State)
	c.Turn, c.MaxTurns = a.Turn, a.MaxTurns
	if n := len(a.Results); n > 0 && !a.Results[n-1].Open {
		c.Outcome = string(a.Results[n-1].Outcome)
	}
	if c.Cause == "" {
		c.Cause = bound(a.Reason)
	}
	if a.Worktree != nil {
		c.Branch = a.Worktree.Branch
	}
	for _, r := range a.Reports { // later reports replace earlier ones of the same kind
		switch r.Kind {
		case seam.DAGReportCompleted:
			c.Completed = bound(r.Text)
		case seam.DAGReportSuggested:
			c.Suggested = bound(r.Text)
		}
	}
	return c
}

// blockers lists the dependencies of a not-yet-started task that ended in a state that stops it.
func blockers(t seam.DAGTaskSnapshot, byKey map[string]seam.DAGTaskSnapshot) []blocker {
	if t.CurrentAttemptID != "" || (t.State != seam.DAGStatePending && t.State != seam.DAGStateReady) {
		return nil
	}
	var out []blocker
	for _, key := range t.Spec.DependsOn {
		d, ok := byKey[key]
		if !ok {
			continue
		}
		var actions string
		switch d.State {
		case seam.DAGStateFailed, seam.DAGStateCancelled, seam.DAGStateInterrupted:
			actions = "retry this dependency (its task_id), or stop_run"
		case seam.DAGStateHeld:
			actions = "rule on its review_hold (accept_anyway, retry_at, cancel_task), or stop_run"
		default:
			continue
		}
		b := blocker{Key: key, TaskID: d.TaskID, State: d.State, Cause: bound(d.Reason), Actions: actions}
		if n := len(d.Attempts); n > 0 {
			b.AttemptID = d.Attempts[n-1].AttemptID
			if b.Cause == "" {
				b.Cause = bound(d.Attempts[n-1].Reason)
			}
		}
		out = append(out, b)
	}
	return out
}

// whyHeld explains a held run whose holds list is empty, so "held" never shows without a reason,
// and says what a cut-off run needs from the agent that started it.
func whyHeld(run *seam.DAGRunSnapshot, blocked []blockedTask, holds int) string {
	if run.State == seam.DAGStateInterrupted {
		return "work was cut off before it finished and nothing continues it: retry each interrupted task (its task_id), or stop_run to close the run"
	}
	if run.State != seam.DAGStateHeld || holds > 0 {
		return ""
	}
	if len(blocked) > 0 {
		return fmt.Sprintf("held with no hold to rule on: %d task(s) cannot start because a dependency ended failed, cancelled, held or interrupted (see blocked); retry that dependency or stop_run", len(blocked))
	}
	return "run state is held but no hold record or blocked dependency was found; see task states and review_hold"
}
