package goalruntime

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Why a goal's outstanding work is cancelled. A paused, blocked or budget
// exhausted goal is held, not ended: its running work finishes and nothing here
// runs. Only a goal an operator stops (or supersedes), or one that completes,
// takes its outstanding children down.
const (
	CauseGoalStopped   = "goal_stopped"
	CauseGoalCompleted = "goal_completed"
)

// ChildJobCanceller asks the job control authority to cancel one command job.
type ChildJobCanceller func(ctx context.Context, goal seam.OpaqueID, job seam.JobTarget, cause string) error

// DAGRunStopper asks the Jobs store to stop one run the goal started.
type DAGRunStopper func(ctx context.Context, goal seam.OpaqueID, run seam.GoalDAGRunObservation, cause string) error

func (r *Runtime) SetChildJobCanceller(cancel ChildJobCanceller) {
	if r != nil {
		r.cancelJob = cancel
	}
}

func (r *Runtime) SetDAGRunStopper(stop DAGRunStopper) {
	if r != nil {
		r.stopRun = stop
	}
}

// endOutstandingWork cancels every child of a goal that ended: conversation
// children, command job children and Jobs runs. Conversation-child handling
// is reported as a group because its callback returns no per-child outcomes.
func (r *Runtime) endOutstandingWork(ctx context.Context, goal, principal seam.OpaqueID, refs []seam.GoalChildOriginReference, cause string) error {
	log := slog.Default()
	var failures error
	jobs, jobErr := r.store.OutstandingChildJobsOf(ctx, goal)
	if jobErr != nil {
		failures = errors.Join(failures, jobErr)
		log.Warn("goal could not list its command job children", "module", "goals", "goal_id", goal, "cause", jobErr.Error(), "effect", "command job children keep running")
	}
	for _, job := range jobs {
		if r.cancelJob == nil {
			log.Warn("goal cannot cancel command job child", "module", "goals", "goal_id", goal, "child_kind", "command_job", "child_id", job.JobID,
				"cause", "job control is not composed", "effect", "child keeps running")
			continue
		}
		if err := r.store.MarkChildCancelCause(ctx, goal, job.JobID, cause); err != nil {
			failures = errors.Join(failures, err)
		}
		r.logChildCancel(goal, "command_job", job.JobID, cause, r.cancelJob(ctx, goal, job, cause), &failures)
	}
	conversations := r.conversationChildRefs(ctx, goal, refs)
	if r.stopChildren != nil && len(conversations) > 0 {
		for _, ref := range conversations {
			if ref.State == "outstanding" {
				log.Info("goal conversation child stop handling started", "module", "goals", "goal_id", goal, "child_id", ref.WorkOriginID, "goal_cause", cause)
			}
		}
		if err := r.stopChildren(ctx, goal, conversations); err != nil {
			failures = errors.Join(failures, err)
			log.Warn("goal conversation child stop handling incomplete", "module", "goals", "goal_id", goal, "cause", err.Error(), "effect", "cancellation outcomes remain incomplete")
		} else {
			log.Info("goal conversation child stop observations recorded", "module", "goals", "goal_id", goal, "goal_cause", cause)
		}
	}
	if r.stopRun != nil {
		runs, err := r.outstandingRunsOf(ctx, goal, principal)
		if err != nil {
			failures = errors.Join(failures, err)
			log.Warn("goal could not list its Jobs runs", "module", "goals", "goal_id", goal, "cause", err.Error(), "effect", "Jobs runs keep running")
		}
		for _, run := range runs {
			r.logChildCancel(goal, "jobs_run", run.RunID, cause, r.stopRun(ctx, goal, run, cause), &failures)
		}
	}
	return failures
}

func (r *Runtime) logChildCancel(goal seam.OpaqueID, kind string, id seam.OpaqueID, cause string, err error, failures *error) {
	if err != nil {
		*failures = errors.Join(*failures, err)
		slog.Default().Warn("goal child cancel failed", "module", "goals", "goal_id", goal, "child_kind", kind, "child_id", id, "cause", err.Error(), "goal_cause", cause, "effect", "child keeps running")
		return
	}
	slog.Default().Info("goal child cancel requested", "module", "goals", "receipt", true, "goal_id", goal, "child_kind", kind, "child_id", id, "cause", cause)
}

func (r *Runtime) outstandingRunsOf(ctx context.Context, goal, principal seam.OpaqueID) ([]seam.GoalDAGRunObservation, error) {
	page, err := r.store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goal, PrincipalID: principal, Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		return nil, err
	}
	if reader, ok := r.dagRunReader.(interface {
		ReadGoalDAGRunsForStop(context.Context, seam.GoalDAGRunQuery) ([]seam.GoalDAGRunObservation, error)
	}); ok {
		return reader.ReadGoalDAGRunsForStop(ctx, seam.GoalDAGRunQuery{GoalID: goal, PrincipalID: principal,
			StandingAgentID: page.Goals[0].Target.StandingAgentID})
	}
	return r.outstandingDAGRuns(ctx, page.Goals[0], principal)
}

// endCompletedGoalWork cancels what a goal that just completed still has
// outstanding; the completion receipt does not carry child refs, so they are read.
func (r *Runtime) endCompletedGoalWork(ctx context.Context, goal, principal seam.OpaqueID) error {
	page, err := r.store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goal, PrincipalID: principal, Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		return err
	}
	return r.endOutstandingWork(ctx, goal, principal, page.Goals[0].ChildOriginRefs, CauseGoalCompleted)
}
