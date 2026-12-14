package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) recoverChildJobWakes(ctx, lifetime context.Context, store commandBoundaryStore, selectCurrent GoalContinuationSelection) error {
	candidates, err := r.store.PendingChildJobWakes(ctx)
	if err != nil {
		return err
	}
	var failures error
	for _, candidate := range candidates {
		if err := r.recoverChildJobWake(ctx, lifetime, store, candidate, selectCurrent); err != nil {
			failures = errors.Join(failures, fmt.Errorf("goal %s child job %s attempt %s: %w", candidate.GoalID, candidate.Job.JobID, candidate.Job.JobAttemptID, err))
		}
	}
	return failures
}

// RetryChildJobWakes examines only durable child-job wake dispositions. It
// never retries a claim or invents a replacement command after uncertainty.
func (r *Runtime) RetryChildJobWakes(ctx, lifetime context.Context, store commandBoundaryStore, selectCurrent GoalContinuationSelection) error {
	if r == nil || r.store == nil || store == nil || selectCurrent == nil {
		return fmt.Errorf("goal child wake retry owner unavailable")
	}
	return r.recoverChildJobWakes(ctx, lifetime, store, selectCurrent)
}

func (r *Runtime) recoverChildJobWake(ctx, lifetime context.Context, store commandBoundaryStore, candidate goals.ChildJobWakeCandidate, selectCurrent GoalContinuationSelection) error {
	finish, coalesced, err := r.store.TryBeginChildJobObservation(ctx, candidate.Job, candidate.State)
	if err != nil {
		return err
	}
	if coalesced {
		return nil
	}
	defer finish()
	// Refresh after waiting for the live owner; the original page is only a
	// candidate and must not authorize work on a changed decision.
	current, err := r.store.PendingChildJobWakes(ctx)
	if err != nil {
		return err
	}
	var found bool
	for _, c := range current {
		if c.GoalID == candidate.GoalID && c.Job == candidate.Job {
			candidate, found = c, true
			break
		}
	}
	if !found {
		return nil
	}
	if candidate.Decision == nil {
		if err := r.store.StartChildJobWake(ctx, candidate.GoalID, candidate.Job); err != nil {
			return err
		}
		outcome := goals.ChildJobOutcome{GoalID: candidate.GoalID, PrincipalID: candidate.PrincipalID}
		if err := r.wakeForChildJob(ctx, lifetime, store, outcome, candidate.Job.JobID, selectCurrent); err != nil {
			return err
		}
		return r.store.FinishChildJobWake(ctx, candidate.GoalID, candidate.Job)
	}
	d := candidate.Decision
	if d.Outcome != seam.GoalBoundaryContinueReady {
		switch d.Outcome {
		case seam.GoalBoundaryJoinInbox, seam.GoalBoundaryAwaitChildren, seam.GoalBoundaryAwaitOperator, seam.GoalBoundaryAwaitProvider, seam.GoalBoundaryNotActive, seam.GoalBoundaryCoverageUnavailable, seam.GoalBoundaryInterruptedByHostShutdown:
			return r.store.FinishChildJobWake(ctx, candidate.GoalID, candidate.Job)
		default:
			return fmt.Errorf("goal child wake decision outcome %q is not recognized; inspect it before retrying", d.Outcome)
		}
	}
	if d.Admission != nil {
		return fmt.Errorf("goal child wake was already admitted; inspect its outcome")
	}
	recovery, ok := store.(resumeWakeRecovery)
	if !ok {
		return fmt.Errorf("goal child wake recovery evidence reader unavailable")
	}
	page, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: candidate.GoalID, PrincipalID: candidate.PrincipalID, Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		return fmt.Errorf("goal child wake target unavailable: %v", err)
	}
	target := page.Goals[0].Target
	if target.ChainState == "unavailable" || target.StandingAgentID == "" {
		cause := target.ChainReason
		if cause == "" {
			cause = "the goal's chat could not be read"
		}
		return fmt.Errorf("goal child wake target is unavailable: %s", cause)
	}
	// A decision made in a chat the goal has left cannot run there; its wake would be withdrawn at delivery.
	// Finish it once the goal's next decision in its current chat exists, otherwise hold it for that decision.
	if !continuationTargetOnCurrentChain(*d, target, candidate.PrincipalID, target.StandingAgentID) {
		if done, err := r.finishIfObsolete(ctx, candidate, *d, target, "not_inspected_goal_moved"); done || err != nil {
			return err
		}
		return movedChildWakeHeld(candidate, *d, target)
	}
	var expected seam.OpaqueID
	if d.InboxBinding != nil {
		expected = d.InboxBinding.InboxItemID
	}
	observed, err := recovery.InspectGoalWakeRecovery(ctx, target, candidate.GoalID, d.ContinuationCommand, expected)
	if err != nil {
		return err
	}
	if observed.State == "live" {
		slog.Default().Debug("goal child wake remains live", "module", "goals", "goal_id", candidate.GoalID, "job_id", candidate.Job.JobID,
			"job_attempt_id", candidate.Job.JobAttemptID, "decision_id", d.DecisionID, "command_id", d.ContinuationCommand, "effect", "existing wake retained; no new wake admitted")
		return nil
	}
	// A wake whose decision the goal has moved past can never be restored (claimed by a turn that never
	// recorded its admission, settled, or prepared and then overtaken): finish it instead of holding it.
	if done, err := r.finishIfObsolete(ctx, candidate, *d, target, observed.State); done || err != nil {
		return err
	}
	if observed.State != "safe" {
		return fmt.Errorf("goal child wake delivery is %s; inspect it before retrying", observed.State)
	}
	_, err = recovery.RestoreGoalWake(ctx, target, candidate.GoalID, d.ContinuationCommand, expected, func(bindCtx context.Context, wake seam.WakeAdmission) error {
		if wake.CommandID != d.ContinuationCommand || (expected != "" && wake.WorkOriginID != expected) {
			return fmt.Errorf("goal child wake prepared identity changed")
		}
		return r.store.RestoreChildJobWakeBinding(bindCtx, candidate, d.DecisionID, wake.WorkOriginID, wake.CommandID)
	})
	if err != nil {
		return err
	}
	return r.store.FinishChildJobWake(ctx, candidate.GoalID, candidate.Job)
}
