package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type resumeKickoffStore interface {
	commandBoundaryStore
	resumeWakeRecovery
}

var _ resumeKickoffStore = (*conversation.Store)(nil)
var _ GoalContinuationSelection = func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
	return seam.RouteModelCoordinate{}, 0, nil
}

// ResumeNotStarted is the plain answer to a saved Resume that started no turn
// for a reason that is not a fault: the goal is active again but waits, or the
// owner moved it straight back to blocked. The Resume stays saved and the goal
// keeps the state the owner gave it; the cause reaches the operator as the
// command's follow-up notice and is not recorded as a failed kickoff.
type ResumeNotStarted struct{ Cause string }

func (e ResumeNotStarted) Error() string { return e.Cause }

// admitCapture keeps the wake the boundary admitted, so the receipt can name
// the operation that will run the turn.
type admitCapture struct {
	commandBoundaryStore
	wake *seam.WakeAdmission
}

func (c *admitCapture) AdmitWake(ctx context.Context, producer *conversation.WorkProducer, cmd seam.WakeCreateCommand, hooks ...conversation.WakeAdmissionCommitHook) (seam.WakeAdmission, error) {
	wake, err := c.commandBoundaryStore.AdmitWake(ctx, producer, cmd, hooks...)
	if err == nil {
		c.wake = &wake
	}
	return wake, err
}

// ResumeKickoff is what the host does after the owner saved a Resume: restore a
// saved unclaimed wake, or bind a fresh continuation in the goal's current
// conversation, and report the one outcome. Every way it can fail to start a
// turn is logged at WARN as "goal resume refused" with its stage and cause, and
// returned so the operator sees it; none ends silently. A continuation that is
// already running is not a refusal: it returns ResumeNotStarted at INFO.
func (r *Runtime) ResumeKickoff(ctx, lifetime context.Context, store resumeKickoffStore, receipt seam.GoalReceipt,
	caller seam.GoalCommandContext, selectRoute GoalContinuationSelection) error {
	page, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: receipt.GoalID, PrincipalID: caller.PrincipalID, Limit: 1})
	if err != nil {
		return resumeFailed(receipt, "goal_read", err)
	}
	if len(page.Goals) != 1 || page.Goals[0].State != seam.GoalActive {
		slog.Default().Info("goal resume continuation skipped", "module", "goals", "receipt", true, "goal_id", receipt.GoalID,
			"command_id", receipt.CommandID, "goal_revision", receipt.Revision, "cause", "goal_not_active_after_resume")
		return nil
	}
	view := page.Goals[0]
	handled, err := r.ReconcileResumeContinuation(ctx, store, receipt, caller.PrincipalID, view.Target)
	var notStarted ResumeNotStarted
	if errors.As(err, &notStarted) {
		return notStarted // a continuation already runs; already logged at INFO, and the goal is not blocked
	}
	if err != nil {
		return resumeFailed(receipt, "reconcile_previous_continuation", err)
	}
	if handled {
		return nil
	}
	route, configRevision, err := selectRoute(ctx, view.Target)
	if err != nil {
		return resumeFailed(receipt, "route_selection", err)
	}
	capture := &admitCapture{commandBoundaryStore: store}
	if err = r.ObserveCommandBoundary(ctx, lifetime, capture, receipt, caller, seam.WorkBindingIntent{}, &route, configRevision); err != nil {
		return resumeFailed(receipt, "boundary_and_wake", err)
	}
	return r.resumeOutcome(ctx, receipt, view, capture.wake)
}

func (r *Runtime) resumeOutcome(ctx context.Context, receipt seam.GoalReceipt, view seam.GoalView, wake *seam.WakeAdmission) error {
	d, err := r.store.ResumeBoundaryDecision(ctx, receipt.GoalID, receipt.CommandID)
	if err != nil {
		return resumeFailed(receipt, "outcome_read", err)
	}
	if d == nil {
		slog.Default().Info("goal resume continuation skipped", "module", "goals", "receipt", true, "goal_id", receipt.GoalID,
			"command_id", receipt.CommandID, "goal_revision", receipt.Revision, "cause", "goal_changed_before_boundary_decision")
		return nil
	}
	switch d.Outcome {
	case seam.GoalBoundaryContinueReady:
		if wake == nil {
			slog.Default().Info("goal resume continuation skipped", "module", "goals", "receipt", true, "goal_id", receipt.GoalID,
				"command_id", receipt.CommandID, "goal_revision", receipt.Revision, "decision_id", d.DecisionID, "cause", "goal_changed_before_wake_bound")
			return nil
		}
		slog.Default().Info("goal resume continuation bound", "module", "goals", "receipt", true, "goal_id", receipt.GoalID,
			"command_id", receipt.CommandID, "goal_revision", receipt.Revision, "decision_id", d.DecisionID, "continuation_command_id", d.ContinuationCommand,
			"operation_id", wake.OperationID, "work_origin_id", wake.WorkOriginID, "conversation_id", wake.Destination.ConversationID,
			"head_id", wake.Destination.HeadID, "generation", wake.Destination.Generation, "restored", false)
		return nil
	case seam.GoalBoundaryAwaitChildren:
		parts := []string{}
		if n := len(view.ChildWorkOrigins); n > 0 {
			parts = append(parts, fmt.Sprintf("%d child job(s)", n))
		}
		for _, run := range d.OutstandingDAGRuns {
			parts = append(parts, "Jobs run "+string(run.RunID))
		}
		return resumeWaiting(receipt, d, "waiting_for_child_work", "No turn started: the goal is waiting for running work to finish ("+strings.Join(parts, ", ")+"). It continues when that ends.")
	case seam.GoalBoundaryAwaitProvider:
		return resumeWaiting(receipt, d, "waiting_for_provider", "No turn started: the model provider was unavailable on the last turn and the goal is waiting to try again; it continues by itself.")
	case seam.GoalBoundaryJoinInbox:
		return resumeWaiting(receipt, d, "joined_queued_input", fmt.Sprintf("No new turn was queued: the conversation already has %d queued item(s) that carry the goal forward when delivered.", len(d.ExistingInboxItems)))
	}
	page, readErr := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: receipt.GoalID, PrincipalID: view.Target.PrincipalID, Limit: 1})
	state, why := "not active", d.Reason
	if readErr == nil && len(page.Goals) == 1 {
		state = string(page.Goals[0].State)
		if b := page.Goals[0].Blocker; b != nil && b.Cause != "" {
			why = b.Cause
		}
	}
	return resumeWaiting(receipt, d, "goal_moved_to_"+state, fmt.Sprintf("No turn started: right after Resume the goal went back to %s (%s).", state, why))
}

func resumeWaiting(receipt seam.GoalReceipt, d *seam.GoalContinuationDecision, code, cause string) error {
	slog.Default().Warn("goal resume refused", "module", "goals", "receipt", true, "goal_id", receipt.GoalID, "command_id", receipt.CommandID,
		"goal_revision", receipt.Revision, "decision_id", d.DecisionID, "stage", "continuation_outcome", "cause", cause, "cause_code", code,
		"outcome", d.Outcome, "effect", "resume saved; no turn queued")
	return ResumeNotStarted{Cause: cause}
}

func resumeFailed(receipt seam.GoalReceipt, stage string, err error) error {
	slog.Default().Warn("goal resume refused", "module", "goals", "receipt", true, "goal_id", receipt.GoalID, "command_id", receipt.CommandID,
		"goal_revision", receipt.Revision, "stage", stage, "cause", err.Error(), "effect", "resume saved; the goal is blocked until the operator resumes it again")
	return fmt.Errorf("Resume saved, but no turn could start (%s): %w", stage, err)
}
