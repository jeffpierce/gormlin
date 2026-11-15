package goalruntime

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type resumeWakeRecovery interface {
	InspectGoalWakeRecovery(context.Context, seam.GoalTarget, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) (conversation.GoalWakeRecovery, error)
	RestoreGoalWake(context.Context, seam.GoalTarget, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, conversation.WakeAdmissionCommitHook) (seam.WakeAdmission, error)
}

// ReconcileResumeContinuation restores only the saved unclaimed wake. handled
// is false only when goal-owned history proves there was no prior wake intent.
func (r *Runtime) ReconcileResumeContinuation(ctx context.Context, store resumeWakeRecovery, receipt seam.GoalReceipt, principal seam.OpaqueID, target seam.GoalTarget) (handled bool, err error) {
	if receipt.Action != seam.GoalResume {
		return false, nil
	}
	d, err := r.store.ResumeRecoveryCandidate(ctx, principal, receipt)
	if err != nil || d == nil {
		return false, err
	}
	if target.PrincipalID != principal || !continuationTargetOnCurrentChain(*d, target, principal, target.StandingAgentID) {
		return true, fmt.Errorf("goal resume recovery: the saved continuation is not on the exact current successor chain")
	}
	if d.Admission != nil {
		return true, fmt.Errorf("goal resume recovery: the previous continuation was admitted; its outcome must be reconciled before further work")
	}
	if d.Outcome == seam.GoalBoundaryJoinInbox || d.ContinuationCommand == "" {
		return true, fmt.Errorf("goal resume recovery: the previous joined inbox outcome is unknown; reconcile it before further work")
	}
	var expected seam.OpaqueID
	if d.InboxBinding != nil {
		expected = d.InboxBinding.InboxItemID
	}
	observed, err := store.InspectGoalWakeRecovery(ctx, target, receipt.GoalID, d.ContinuationCommand, expected)
	if err != nil {
		return true, err
	}
	switch observed.State {
	case "safe":
		_, err = store.RestoreGoalWake(ctx, target, receipt.GoalID, d.ContinuationCommand, expected, func(bindCtx context.Context, admitted seam.WakeAdmission) error {
			if admitted.CommandID != d.ContinuationCommand || (expected != "" && admitted.WorkOriginID != expected) {
				return fmt.Errorf("goal resume recovery: prepared wake identity changed")
			}
			return r.store.RestoreResumeBinding(bindCtx, principal, receipt, d.DecisionID, admitted.WorkOriginID, admitted.CommandID)
		})
		return true, err
	case "claimed":
		return true, fmt.Errorf("goal resume recovery: the previous continuation was claimed; its outcome is not yet known")
	case "live":
		return true, fmt.Errorf("goal resume recovery: the previous continuation is still present; refresh its outcome before continuing")
	case "missing":
		return true, fmt.Errorf("goal resume recovery: no complete prepared-wake evidence exists; the previous outcome is unknown")
	case "settled":
		// A durable withdrawal before any claim proves that exact wake had no
		// effect. Resume may create a new continuation without replaying it.
		return false, nil
	default:
		return true, fmt.Errorf("goal resume recovery: unrecognized wake recovery state %q", observed.State)
	}
}
