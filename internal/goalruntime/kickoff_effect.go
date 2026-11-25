package goalruntime

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// kickoffEffect is what happened after a saved Create or Resume.
type kickoffEffect struct {
	// Disposition is started_or_nothing_to_start, not_started, state_changed or
	// failed; empty when no kickoff ran, and then Skipped says why.
	Disposition string
	Cause       string
	// Joined: not started because the goal joined a turn already running or
	// input already queued, which carries it forward.
	Joined  bool
	Skipped string
}

// kickoffSkipped says why no kickoff runs after this receipt; empty when one runs.
func (r *Runtime) kickoffSkipped(ctx context.Context, receipt seam.GoalReceipt, caller seam.GoalCommandContext) string {
	switch {
	case receipt.Action != seam.GoalCreate && receipt.Action != seam.GoalResume:
		return "only a create or resume starts a turn"
	case r.kickoff == nil:
		return "no goal continuation owner is composed"
	case caller.DeferKickoff:
		return "the caller starts the turn itself"
	case receipt.State != seam.GoalActive:
		return "the goal is " + string(receipt.State)
	case r.creatingOperationObserves(ctx, receipt, caller):
		return "the creating operation's own boundary continues the goal"
	}
	return ""
}

// runKickoff starts the goal's turn after a saved Create or Resume and logs the
// one control effect. A wait or a joined turn is not an error.
func (r *Runtime) runKickoff(ctx context.Context, receipt seam.GoalReceipt, caller seam.GoalCommandContext, arrived time.Time) (kickoffEffect, error) {
	switch kickoff := r.kickoff(ctx, receipt, caller).(type) {
	case ResumeNotStarted:
		logControlEffect(receipt, "not_started", kickoff.Cause, arrived)
		return kickoffEffect{Disposition: "not_started", Cause: kickoff.Cause, Joined: kickoff.Joined}, nil
	case resumeStateChanged:
		logControlEffect(receipt, "state_changed", kickoff.Error(), arrived)
		return kickoffEffect{Disposition: "state_changed", Cause: kickoff.Error()}, kickoff
	case nil:
		logControlEffect(receipt, "started_or_nothing_to_start", "", arrived)
		return kickoffEffect{Disposition: "started_or_nothing_to_start"}, nil
	default:
		recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		recordErr := r.store.RecordCommandContinuationFailure(recordCtx, receipt, kickoff.Error())
		cancel()
		err := errors.Join(kickoff, recordErr)
		logControlEffect(receipt, "failed", err.Error(), arrived)
		return kickoffEffect{Disposition: "failed", Cause: err.Error()}, err
	}
}
