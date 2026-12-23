package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reasonWorktreeAdd is gitworktree's cause for a `git worktree add` that failed.
const reasonWorktreeAdd = "worktree_add"

// worktreeHoldDoc is a task held because the worktree of its next start could
// not be made: its first start, or an attempt a review ordered. No attempt was
// saved for that start and no child exists, so nothing runs and nothing is
// retried by itself: Retry starts the task again, Cancel ends it.
type worktreeHoldDoc struct {
	Starts int  `json:"starts"` // failed starts; the next one uses its own worktree and branch name
	Held   bool `json:"held,omitempty"`
}

// worktreeNotMade marks a failure of the worktree creation itself. The task
// has no child and no attempt then, whatever git left behind.
type worktreeNotMade struct{ error }

func (e worktreeNotMade) Unwrap() error { return e.error }

// heldForWorktree also accepts a task an older build held for the same cause.
func heldForWorktree(t *taskDoc) bool {
	return t != nil && t.State == "held" && t.QueuedRetry == nil && t.MergeConflict == nil &&
		((t.WorktreeHold != nil && t.WorktreeHold.Held) || (t.Current == "" && t.Reason == reasonWorktreeAdd))
}

// reviewsHeldForWorktree reports whether t is a reviewer that waits for the
// next result of a task held for its worktree: nothing runs for it either.
func reviewsHeldForWorktree(r *runDoc, t *taskDoc) bool {
	a := r.currentAttempt(t)
	return a != nil && a.Verdict != nil && a.Verdict.Outcome == seam.DAGVerdictEscalating && heldForWorktree(r.task(a.Verdict.ReviewedTaskID))
}

// endWorktreeHold leaves the count of failed starts, which names the next worktree.
func (t *taskDoc) endWorktreeHold() {
	if t.WorktreeHold != nil {
		t.WorktreeHold.Held = false
	}
}

// holdForWorktree holds t on the run copy and owes the parent the notice.
func holdForWorktree(r *runDoc, t *taskDoc, cause error) {
	if t.WorktreeHold == nil {
		t.WorktreeHold = &worktreeHoldDoc{}
	}
	t.WorktreeHold.Starts++
	t.WorktreeHold.Held = true
	started := "its worker never started"
	if t.Current != "" {
		started = "the attempt the review ordered never started"
	}
	r.oweNotice(seam.DAGNoticeWorktree, t, "", int64(t.WorktreeHold.Starts),
		"the task is held. Its worktree could not be made, so "+started+".\n\nCause: "+cutText(cause.Error(), 2048)+
			"\n\nActions: retry makes a new worktree and starts the task. cancel ends the task.")
}

// holdStepForWorktree holds the task of an attempt a review ordered, whose
// worktree could not be made. The order stays on the task for the Retry.
func (s *Store) holdStepForWorktree(ctx context.Context, runID, taskID seam.OpaqueID, cause error) (held bool, err error) {
	reason := refusalReason(cause)
	starts := 0
	err = s.admissionMutate(ctx, runID, func(r *runDoc) error {
		t := r.task(taskID)
		if r.StopRequested || t == nil || t.QueuedRetry != nil || !(t.Pending != nil && t.State == "pending" || awaitingEscalationAdvance(t)) {
			return errNoChange
		}
		t.State, t.Reason = "held", reason
		holdForWorktree(r, t, cause)
		starts = t.WorktreeHold.Starts
		r.appendLog("task_held", string(taskID), string(t.Current), reason, "")
		refreshRunState(r)
		r.touch()
		return nil
	})
	if err == nil && starts > 0 {
		s.admissionLogger(ctx).Info("DAG attempt ordered by a review is held for its worktree", "module", "dag", "receipt", true, "run_id", runID, "task_id", taskID,
			"cause", reason, "failed_starts", starts, "effect", "not started again by itself; retry makes a new worktree, cancel ends the task")
	}
	return err == nil && starts > 0, err
}

// acceptWorktreeRetry makes the held task ready again, or puts back the
// attempt a review ordered; the pass this write wakes starts it. That start
// has no attempt yet, so the receipt names none.
func (s *Store) acceptWorktreeRetry(ctx context.Context, cmd seam.DAGTaskCommand, begin jobfiles.DAGReplayBegin, request []byte, by ruler, moved *retrySourceMove) (seam.DAGMutation, error) {
	out := seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(),
		RunID: cmd.RunID, TaskID: cmd.TaskID, Disposition: reasonRetryQueued}
	starts := 0
	err := s.mutateRun(cmd.RunID, true, func(r *runDoc) error {
		if err := qualifyRunPrincipal(r.Principal, cmd.Endpoint.PrincipalID); err != nil {
			return err
		}
		t := r.task(cmd.TaskID)
		if r.StopRequested || !heldForWorktree(t) {
			*moved = retrySourceMove{priorState: "held", stopChanged: r.StopRequested}
			if t != nil {
				moved.currentAttemptID, moved.currentState = t.Current, t.State
			}
			return errRetrySourceMoved
		}
		if t.WorktreeHold == nil {
			t.WorktreeHold = &worktreeHoldDoc{Starts: 1}
		}
		t.endWorktreeHold()
		starts = t.WorktreeHold.Starts
		t.State, t.Reason = "ready", ""
		if t.Current != "" {
			t.State, t.Reason = "pending", reasonEscalating
		}
		refreshRunState(r)
		row := r.appendLog("task_ready", string(t.ID), "", "worktree_retry", "")
		row.CommandID, row.ReceiptID = string(cmd.CommandID), string(out.ReceiptID)
		r.touch()
		out.Revision = r.Revision
		marker := &runControlReplayMarker{IntentJobID: begin.Job.ID, IntentGeneration: begin.Record.Generation, PrincipalID: cmd.Endpoint.PrincipalID, CommandID: cmd.CommandID, Request: request}
		attachControlReplayMarker(context.WithValue(ctx, controlReplayKey{}, marker), r, out)
		return nil
	}, nil)
	if err == nil {
		s.replayLog().Info("DAG task held for its worktree starts again", "module", "dag", "receipt", true, "run_id", cmd.RunID, "task_id", cmd.TaskID,
			"command_id", cmd.CommandID, "retried_by", by.Actor, "failed_starts", starts, "cause", "retry", "effect", "the next pass makes a new worktree and starts the task")
	}
	return out, err
}
