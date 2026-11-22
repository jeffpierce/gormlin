package goalruntime

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type resumeWakeRecovery interface {
	InspectGoalWakeRecovery(context.Context, seam.GoalTarget, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) (conversation.GoalWakeRecovery, error)
	RestoreGoalWake(context.Context, seam.GoalTarget, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, conversation.WakeAdmissionCommitHook) (seam.WakeAdmission, error)
}

// ReconcileResumeContinuation restores only the saved unclaimed wake. handled
// is false when goal-owned history proves there was no prior wake intent, or
// when the saved continuation belonged to a previous process: operations and
// inbox items end with the process, so what such a decision names can never
// finish, and Resume binds a fresh continuation instead of waiting on it.
func (r *Runtime) ReconcileResumeContinuation(ctx context.Context, store resumeWakeRecovery, receipt seam.GoalReceipt, principal seam.OpaqueID, target seam.GoalTarget) (handled bool, err error) {
	if receipt.Action != seam.GoalResume {
		return false, nil
	}
	d, err := r.store.ResumeRecoveryCandidate(ctx, principal, receipt)
	if err != nil || d == nil {
		return false, err
	}
	operationHeld, itemHeld := r.store.ContinuationHeldInProcess(*d)
	if d.Admission != nil {
		if operationHeld {
			return true, fmt.Errorf("goal resume recovery: the previous continuation is still running as operation %s; it decides the next step when it ends", d.Admission.OperationID)
		}
		return false, r.supersedeDeadContinuation(ctx, receipt, *d, "admitted_operation_ended_with_previous_process")
	}
	if d.Outcome == seam.GoalBoundaryJoinInbox || d.ContinuationCommand == "" {
		if itemHeld {
			return true, fmt.Errorf("goal resume recovery: the previously joined queued input is still held by this process; refresh its outcome before continuing")
		}
		return false, r.supersedeDeadContinuation(ctx, receipt, *d, "joined_inbox_item_ended_with_previous_process")
	}
	if target.PrincipalID != principal || !continuationTargetOnCurrentChain(*d, target, principal, target.StandingAgentID) {
		return true, fmt.Errorf("goal resume recovery: the saved continuation is not on the exact current successor chain")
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
		wake, err := store.RestoreGoalWake(ctx, target, receipt.GoalID, d.ContinuationCommand, expected, func(bindCtx context.Context, admitted seam.WakeAdmission) error {
			if admitted.CommandID != d.ContinuationCommand || (expected != "" && admitted.WorkOriginID != expected) {
				return fmt.Errorf("goal resume recovery: prepared wake identity changed")
			}
			return r.store.RestoreResumeBinding(bindCtx, principal, receipt, d.DecisionID, admitted.WorkOriginID, admitted.CommandID)
		})
		if err == nil {
			slog.Default().Info("goal resume continuation bound", "module", "goals", "receipt", true, "goal_id", receipt.GoalID, "command_id", receipt.CommandID,
				"goal_revision", receipt.Revision, "decision_id", d.DecisionID, "continuation_command_id", d.ContinuationCommand, "operation_id", wake.OperationID,
				"work_origin_id", wake.WorkOriginID, "conversation_id", wake.Destination.ConversationID, "restored", true)
		}
		return true, err
	case "claimed", "missing":
		if itemHeld {
			return true, fmt.Errorf("goal resume recovery: the previous continuation is %s by this process; its outcome is not yet known", observed.State)
		}
		return false, r.supersedeDeadContinuation(ctx, receipt, *d, "wake_"+observed.State+"_by_previous_process")
	case "live":
		return true, fmt.Errorf("goal resume recovery: the previous continuation is still present; refresh its outcome before continuing")
	case "settled":
		// A durable withdrawal before any claim proves that exact wake had no
		// effect. Resume may create a new continuation without replaying it.
		return false, nil
	default:
		return true, fmt.Errorf("goal resume recovery: unrecognized wake recovery state %q", observed.State)
	}
}

// supersedeDeadContinuation records, on the goal and in the log, that the saved
// continuation died with the previous process and is not waited on. A failure to
// write the goal record is returned: the Resume then stops with that cause
// instead of silently continuing past an unrecorded decision.
func (r *Runtime) supersedeDeadContinuation(ctx context.Context, receipt seam.GoalReceipt, d seam.GoalContinuationDecision, cause string) error {
	var operationID, itemID seam.OpaqueID
	if d.Admission != nil {
		operationID, itemID = d.Admission.OperationID, d.Admission.InboxItemID
	} else if d.InboxBinding != nil {
		itemID = d.InboxBinding.InboxItemID
	}
	err := r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "superseded", CauseCode: "resume_dead_continuation",
		Cause: "Resume replaced a continuation that ended with the previous process (" + cause + ").", Target: d.Target.Current})
	slog.Default().Info("goal resume dead continuation superseded", "module", "goals", "receipt", true, "goal_id", receipt.GoalID,
		"command_id", receipt.CommandID, "resume_revision", receipt.Revision, "decision_id", d.DecisionID, "dead_operation_id", operationID,
		"dead_inbox_item_id", itemID, "cause", cause, "record_failed", err != nil, "effect", "a fresh continuation is bound to the goal's current conversation")
	return err
}
