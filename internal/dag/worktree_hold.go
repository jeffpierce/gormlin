package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reasonWorktreeAdd is gitworktree's cause for a `git worktree add` that failed.
const reasonWorktreeAdd = "worktree_add"

// worktreeHoldDoc is a task held because the worktree of its first start could
// not be made. No attempt was saved and no child exists, so nothing runs and
// nothing is retried by itself: Retry starts the task again, Cancel ends it.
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
	return t != nil && t.State == "held" && t.Current == "" && t.QueuedRetry == nil && t.MergeConflict == nil &&
		((t.WorktreeHold != nil && t.WorktreeHold.Held) || t.Reason == reasonWorktreeAdd)
}

// holdForWorktree holds t on the run copy and owes the parent the notice.
func holdForWorktree(r *runDoc, t *taskDoc, cause error) {
	if t.WorktreeHold == nil {
		t.WorktreeHold = &worktreeHoldDoc{}
	}
	t.WorktreeHold.Starts++
	t.WorktreeHold.Held = true
	r.oweNotice(seam.DAGNoticeWorktree, t, "", int64(t.WorktreeHold.Starts),
		"the task is held. Its worktree could not be made, so its worker never started.\n\nCause: "+cutText(cause.Error(), 2048)+
			"\n\nActions: retry makes a new worktree and starts the task. cancel ends the task.")
}

// acceptWorktreeRetry makes the held task ready again; the pass this write
// wakes starts it. There is no source attempt, so the receipt names none.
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
		t.WorktreeHold.Held, starts = false, t.WorktreeHold.Starts
		t.State, t.Reason = "ready", ""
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
