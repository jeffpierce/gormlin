package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Stop ends what is running; it does not forbid starting the work again. A
// stopped run starts nothing by itself (the executor's advance and the goal
// release skip it), but an explicit retry or review ruling by the person, or
// by the run's parent agent, reopens it: the Stop is cleared in the same run
// write that reserves the new attempt.

type runReopenKey struct{}

// runReopen is the authority to reopen one stopped run, carried from the
// retry's qualification to the admission write that reserves the attempt.
type runReopen struct {
	by           ruler
	stopSequence int64 // the Stop the retry was qualified against
	reopened     bool
	stoppedAt    string
}

func withRunReopen(ctx context.Context, reopen *runReopen) context.Context {
	if reopen == nil {
		return ctx
	}
	return context.WithValue(ctx, runReopenKey{}, reopen)
}

func runReopenFrom(ctx context.Context) *runReopen {
	reopen, _ := ctx.Value(runReopenKey{}).(*runReopen)
	return reopen
}

// lastStop is the newest Stop entry in the run log: its sequence and time, or
// the durable fence sequence when its log entry has aged out.
func lastStop(r *runDoc) (int64, string) {
	for i := len(r.Logs) - 1; i >= 0; i-- {
		if r.Logs[i].Event == "run_stop_requested" {
			return r.Logs[i].Sequence, r.Logs[i].CreatedAt
		}
	}
	return r.StopSequence, ""
}

// newRunReopen qualifies a reopen of a stopped run for one task: the task must
// have nothing left running, so a retry never races the attempt its Stop is
// still waiting on.
func newRunReopen(run *runDoc, taskID seam.OpaqueID, by ruler) (*runReopen, error) {
	t := run.task(taskID)
	if t == nil {
		return nil, invalid("task_missing", "The DAG task does not exist.")
	}
	if t.State != "completed" && t.State != "failed" && t.State != "cancelled" {
		return nil, held("retry_attempt_live", "This task's attempt is still running and was asked to stop. Retry it after that attempt ends.")
	}
	sequence, _ := lastStop(run)
	return &runReopen{by: by, stopSequence: sequence}, nil
}

// reviewReopen is the reopen authority of a review ruling that starts work
// (accept_anyway or retry_at) on a stopped run; reviewRuler has already
// qualified the ruler. A cancel_task ruling starts nothing and reopens nothing.
func (s *Store) reviewReopen(ctx context.Context, cmd seam.DAGTaskCommand, by ruler) (*runReopen, error) {
	if cmd.Action == seam.DAGActionCancelTask {
		return nil, nil
	}
	var reopen *runReopen
	err := s.admissionRead(ctx, cmd.RunID, func(r *runDoc) error {
		if r.StopRequested {
			sequence, _ := lastStop(r)
			reopen = &runReopen{by: by, stopSequence: sequence}
		}
		return nil
	})
	return reopen, err
}

// reopenAtAdmission clears the Stop in the admission write that reserves the
// retried attempt. Without a reopen authority, or when the run was stopped
// again after the retry was qualified, the fence holds.
func reopenAtAdmission(ctx context.Context, r *runDoc, taskID seam.OpaqueID) error {
	if !r.StopRequested {
		return nil
	}
	reopen := runReopenFrom(ctx)
	if reopen == nil {
		return held("run_stop_requested", "This run was stopped, so it starts nothing by itself. Retry one of its tasks to reopen it.")
	}
	if sequence, _ := lastStop(r); sequence != reopen.stopSequence {
		return held("run_stop_requested", "The run was stopped again while this retry was starting. Retry the task again to reopen it.")
	}
	reopenStoppedRun(r, reopen, taskID)
	return nil
}

// reopenStoppedRun clears the Stop and puts back the tasks it cancelled before
// they ever started, so the run goes on from there. Tasks the Stop settled
// after an attempt keep that outcome until each is retried. The run log
// records the reopening next to the Stop.
func reopenStoppedRun(r *runDoc, reopen *runReopen, taskID seam.OpaqueID) {
	_, reopen.stoppedAt = lastStop(r)
	r.StopRequested = false
	reopen.reopened = true
	parents := map[seam.OpaqueID]bool{}
	for _, e := range r.Edges {
		parents[e.Child] = true
	}
	for _, t := range r.Tasks {
		if t.State != "cancelled" || t.Reason != reasonStoppedBeforeAdmission || t.QueuedRetry != nil || len(t.Attempts) > 0 || t.ID == taskID {
			continue
		}
		t.State, t.Reason = "pending", ""
		t.endWorktreeHold() // a Stop saved by an older build left it
		if !parents[t.ID] {
			t.State = "ready"
		}
		r.appendLog("task_reopened", string(t.ID), "", "run_reopened", "")
	}
	r.appendLog("run_reopened", string(taskID), "", "by "+rulerLabel(reopen.by.Actor)+": retry reopened the stopped run", "")
	refreshReadyTasks(r)
}

// logRunReopened writes the receipt of a reopened run once its write is saved.
func (s *Store) logRunReopened(ctx context.Context, reopen *runReopen, runID, taskID seam.OpaqueID) {
	if reopen == nil || !reopen.reopened {
		return
	}
	s.admissionLogger(ctx).Info("DAG run reopened by retry", "module", "dag", "receipt", true, "run_id", runID, "task_id", taskID,
		"retried_by", reopen.by.Actor, "conversation_id", reopen.by.ConversationID, "stopped_at", reopen.stoppedAt,
		"effect", "the Stop is cleared; tasks it cancelled before they started wait for their dependencies again")
}
