package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildJobReader reads one command job's record for the restart pass; found
// is false when the job file no longer exists.
type ChildJobReader func(context.Context, seam.JobTarget) (seam.JobRecord, bool, error)

func (r *Runtime) LinkGoalChildJobToParentOperation(ctx context.Context, parent seam.OpaqueID, job seam.JobTarget) (seam.GoalExecutionSnapshot, bool, error) {
	return r.store.LinkGoalChildJobToParentOperation(ctx, parent, job)
}

// ObserveChildJobTerminal records a goal-linked command job's terminal state
// on its child record. When the goal was parked on child work it continues
// once, through the goal command boundary keyed by the job id: the first
// decision for a boundary stands, so a repeated observation admits nothing new.
func (r *Runtime) ObserveChildJobTerminal(ctx, lifetime context.Context, store commandBoundaryStore, job seam.JobRecord, selectCurrent GoalContinuationSelection) error {
	if r == nil || r.store == nil || job.State != seam.JobTerminal {
		return fmt.Errorf("goal child job observation lacks a terminal job")
	}
	return r.recordChildJob(ctx, lifetime, store, job.JobTarget, childJobState(job.Outcome), job.UpdatedAt, selectCurrent)
}

// ReconcileChildJobs resolves goal-linked command jobs that ended while no
// terminal observer was composed. Jobs recovery settles a job interrupted by a
// restart before goals are composed, so its child record is resolved here. A
// job whose file is gone is recorded interrupted; a running job is left to the
// terminal observer.
func (r *Runtime) ReconcileChildJobs(ctx, lifetime context.Context, store commandBoundaryStore, read ChildJobReader, selectCurrent GoalContinuationSelection) error {
	if r == nil || r.store == nil || read == nil {
		return fmt.Errorf("goal child job reconciliation lacks the goal store or job reader")
	}
	targets, err := r.store.OutstandingChildJobs(ctx)
	if err != nil {
		return err
	}
	var failures error
	resolved, running, missing := 0, 0, 0
	for _, target := range targets {
		job, found, readErr := read(ctx, target)
		if readErr != nil {
			failures = errors.Join(failures, readErr)
			continue
		}
		state, at := "interrupted", time.Now().UTC()
		switch {
		case !found:
			missing++
			slog.Default().Warn("goal child job file missing; recorded interrupted", "module", "goals", "job_id", target.JobID, "cause", "job file missing", "effect", "child recorded interrupted",
				"job_attempt_id", target.JobAttemptID)
		case job.State != seam.JobTerminal:
			running++
			continue
		default:
			state, at = childJobState(job.Outcome), job.UpdatedAt
		}
		if recordErr := r.recordChildJob(ctx, lifetime, store, target, state, at, selectCurrent); recordErr != nil {
			failures = errors.Join(failures, recordErr)
			continue
		}
		resolved++
	}
	slog.Default().Info("goal child jobs reconciled", "module", "goals", "receipt", true, "inspected", len(targets),
		"resolved", resolved, "running", running, "missing", missing, "failed", len(targets)-resolved-running)
	return failures
}

func (r *Runtime) recordChildJob(ctx, lifetime context.Context, store commandBoundaryStore, target seam.JobTarget, state string, at time.Time, selectCurrent GoalContinuationSelection) error {
	outcome, found, err := r.store.RecordGoalChildJobOutcome(ctx, target, state, at)
	if err != nil || !found || !outcome.Recorded {
		return err
	}
	r.notifyAccountingChange(ctx, outcome.GoalID)
	if !outcome.Continue {
		return nil
	}
	if err = r.wakeForChildJob(ctx, lifetime, store, outcome, target.JobID, selectCurrent); err != nil {
		recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		return errors.Join(err, r.store.RecordChildJobContinuationFailure(recordCtx, outcome.GoalID, target.JobID, err.Error()))
	}
	return nil
}

func (r *Runtime) wakeForChildJob(ctx, lifetime context.Context, store commandBoundaryStore, outcome goals.ChildJobOutcome, job seam.OpaqueID, selectCurrent GoalContinuationSelection) error {
	if store == nil || selectCurrent == nil {
		return fmt.Errorf("goal child job wake lacks the conversation store or current selection")
	}
	page, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: outcome.GoalID, PrincipalID: outcome.PrincipalID, Limit: 1})
	if err != nil {
		return err
	}
	if len(page.Goals) != 1 {
		return fmt.Errorf("goal child job wake target is unavailable")
	}
	target := page.Goals[0].Target
	route, revision, err := selectCurrent(ctx, target)
	if err != nil {
		return err
	}
	receipt := seam.GoalReceipt{GoalID: outcome.GoalID, CommandID: job}
	caller := seam.GoalCommandContext{PrincipalID: outcome.PrincipalID, SourceConversationID: target.Current.ConversationID}
	return r.ObserveCommandBoundary(ctx, lifetime, store, receipt, caller, seam.WorkBindingIntent{}, &route, revision)
}

// conversationChildRefs keeps the delegated conversation children a goal stop
// cancels. A command job child keeps running under its own lifetime and Jobs
// controls; its end is still recorded on the stopped goal.
func (r *Runtime) conversationChildRefs(ctx context.Context, goal seam.OpaqueID, refs []seam.GoalChildOriginReference) []seam.GoalChildOriginReference {
	out := append([]seam.GoalChildOriginReference(nil), refs...)
	jobs, err := r.store.ChildJobOrigins(ctx, goal)
	if err != nil {
		slog.Default().Warn("goal stop could not tell command job children apart", "module", "goals", "goal_id", goal, "cause", err.Error(), "effect", "stop treats all children as conversation children")
		return out
	}
	kept := out[:0]
	for _, ref := range out {
		if !jobs[ref.WorkOriginID] {
			kept = append(kept, ref)
		} else if ref.State == "outstanding" {
			slog.Default().Info("goal stop leaves child command job running", "module", "goals", "goal_id", goal, "job_id", ref.WorkOriginID)
		}
	}
	return kept
}

func childJobState(outcome seam.JobOutcome) string {
	switch outcome {
	case seam.JobSucceeded:
		return "completed"
	case seam.JobCancelled:
		return "canceled"
	case seam.JobInterrupted:
		return "interrupted"
	default:
		return "failed"
	}
}
