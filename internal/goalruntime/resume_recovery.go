package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type resumeWakeRecovery interface {
	InspectGoalWakeRecovery(context.Context, seam.GoalTarget, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) (conversation.GoalWakeRecovery, error)
	RestoreGoalWake(context.Context, seam.GoalTarget, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID, conversation.WakeAdmissionCommitHook) (seam.WakeAdmission, error)
}

// ReconcileResumeContinuation restores only the saved unclaimed wake. handled
// is false when goal-owned history proves there was no prior wake intent, or
// when the saved continuation can never finish: operations and inbox items end
// with the process, so a decision from a previous process, or one aimed off the
// goal's current conversation chain, is superseded and Resume binds a fresh
// continuation instead of waiting on it. When the saved continuation is still
// live in this process (running, queued or held) it returns ResumeNotStarted:
// one continuation runs at a time, the goal is not blocked, and the running one
// decides the next step when it ends.
func (r *Runtime) ReconcileResumeContinuation(ctx context.Context, store resumeWakeRecovery, receipt seam.GoalReceipt, principal seam.OpaqueID, target seam.GoalTarget) (handled bool, err error) {
	if receipt.Action != seam.GoalResume {
		return false, nil
	}
	d, err := r.store.ResumeRecoveryCandidate(ctx, principal, receipt)
	if errors.Is(err, goals.ErrResumeRevisionChanged) {
		return true, ResumeNotStarted{Cause: "The goal changed after Resume; no continuation was started."}
	}
	if errors.Is(err, goals.ErrContinuationInactive) {
		return true, ResumeNotStarted{Cause: "a continuation already took over", Joined: true}
	}
	if err != nil || d == nil {
		return false, err
	}
	operationHeld, itemHeld := r.store.ContinuationHeldInProcess(*d)
	if d.Admission != nil {
		if operationHeld {
			return true, resumeAlreadyRunning(receipt, *d, "operation "+string(d.Admission.OperationID)+" is running")
		}
		return false, r.supersedeDeadContinuation(ctx, receipt, *d, "admitted_operation_ended_with_previous_process")
	}
	if d.Outcome == seam.GoalBoundaryJoinInbox || d.ContinuationCommand == "" {
		if itemHeld {
			return true, resumeAlreadyRunning(receipt, *d, "the joined queued input is still held by this process")
		}
		return false, r.supersedeDeadContinuation(ctx, receipt, *d, "joined_inbox_item_ended_with_previous_process")
	}
	if target.PrincipalID != principal || !continuationTargetOnCurrentChain(*d, target, principal, target.StandingAgentID) {
		// Aimed off this goal's conversation chain, the saved wake can never run for it: replace it. A wake
		// saved before the goal was moved is the usual case (the Resume a move sends lands here); its item in
		// the chat the goal left is withdrawn at delivery (goals.InboxLifecycleCause), so nothing runs twice.
		cause := "saved_continuation_target_not_on_current_chain"
		if target.PrincipalID == principal && r.continuationLineage(receipt.GoalID, *d, target, target.StandingAgentID) == lineageMovedFrom {
			cause = "saved_continuation_in_chat_goal_moved_from"
		}
		return false, r.supersedeDeadContinuation(ctx, receipt, *d, cause)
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
		if errors.Is(err, goals.ErrResumeRevisionChanged) {
			return true, ResumeNotStarted{Cause: "The goal changed after Resume; no continuation was started."}
		}
		return true, err
	case "claimed", "missing":
		if itemHeld {
			return true, resumeAlreadyRunning(receipt, *d, "the saved continuation is "+observed.State+" by this process")
		}
		return false, r.supersedeDeadContinuation(ctx, receipt, *d, "wake_"+observed.State+"_by_previous_process")
	case "live":
		return true, resumeAlreadyRunning(receipt, *d, "the saved continuation is queued")
	case "settled":
		// A durable withdrawal before any claim proves that exact wake had no
		// effect. Resume may create a new continuation without replaying it.
		return false, nil
	default:
		return true, fmt.Errorf("goal resume recovery: unrecognized wake recovery state %q", observed.State)
	}
}

// resumeAlreadyRunning is the plain answer to a Resume that finds a continuation of this goal live in
// this process: nothing is started and nothing is recorded as a failure. The Resume itself already acted
// (the goal is active again, saved before this runs); only a second paid turn is held back. A pause does not
// end a running turn, so a Resume soon after one meets that turn still running. Starting another would queue a
// duplicate continuation behind it, and cancelling it would throw away paid work the operator did not ask to
// stop. The running turn's own boundary sees the goal active and decides the next step when it ends.
func resumeAlreadyRunning(receipt seam.GoalReceipt, d seam.GoalContinuationDecision, detail string) error {
	running := seam.OpaqueID("")
	if d.Admission != nil {
		running = d.Admission.OperationID
	}
	slog.Default().Info("goal resume continuation already running", "module", "goals", "receipt", true, "goal_id", receipt.GoalID, "command_id", receipt.CommandID,
		"resume_revision", receipt.Revision, "receipt_id", receipt.ReceiptID, "decision_id", d.DecisionID, "running_operation_id", running, "detail", detail,
		"effect", "resume saved and the goal is active; no second continuation started; the running turn decides the next step when it ends")
	return ResumeNotStarted{Cause: "a continuation is already running", Joined: true}
}

// supersedeDeadContinuation records, on the goal and in the log, that the saved
// continuation can no longer finish (it died with the previous process or is
// aimed off the goal's chain) and is not waited on. A failure to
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
		Cause: "Resume replaced a continuation that can no longer finish (" + cause + ").", Target: d.Target.Current})
	slog.Default().Info("goal resume dead continuation superseded", "module", "goals", "receipt", true, "goal_id", receipt.GoalID,
		"command_id", receipt.CommandID, "resume_revision", receipt.Revision, "decision_id", d.DecisionID, "dead_operation_id", operationID,
		"dead_inbox_item_id", itemID, "cause", cause, "record_failed", err != nil, "effect", "a fresh continuation is bound to the goal's current conversation")
	return err
}
