package message

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// attributeGoalUsage records a goal-bound operation's admitted attempt as the
// goal's usage at the revision the operation captured, before the request is
// sent. The captured snapshot decides membership, not the goal's current
// state: an operation that completed its goal still spends that goal's usage
// on its remaining requests. A new operation is captured only under an active
// goal, so it is not goal-bound after completion.
//
// A failed membership write alone does not stop the request: it is sent, not
// counted against the goal (gormlin:189 #7, gormlin:199), once the attempt is
// written as unallocated on the goal, so its accounting reads partial. When
// neither row can be written, it returns the cause and the request is not
// sent: a request with no written trace on its goal would leave the goal's
// accounting reading complete after a restart.
func (a *Authority) attributeGoalUsage(ctx context.Context, job *dispatchJob, attempt seam.OpaqueID) error {
	if err := a.recordUnallocatedGoalUsage(ctx, job, attempt); err != nil {
		return err
	}
	goal := job.op.goalExecution
	if goal == nil {
		return nil
	}
	role, _, _ := goalWorkAttribution(job.cmd.Origin)
	if goal.WorkRole == "delegated" && role == "primary" {
		log := a.logWith(job.op.operationID, job.op.traceID).With("receipt", true, "goal_id", goal.GoalID,
			"conversation_id", goal.ConversationID, "attempt_id", attempt)
		writer, ok := a.goalUsage.(seam.GoalWokenChildUsageWriter)
		err := errors.New("durable woken child attribution writer unavailable")
		if ok {
			err = writer.AttributeWokenChildUsage(ctx, *goal, attempt)
		}
		if err != nil {
			log.Error("message: woken child usage attribution failed", "cause", err.Error(), "effect", "provider request withheld")
			return err
		}
		log.Info("message: woken child usage attributed", "cause", "woken_child_turn", "effect", "membership persisted before provider handoff")
		return nil
	}
	if a.goalUsage == nil {
		return nil
	}
	err := a.goalUsage.AttributeUsageAttempt(ctx, goal.GoalID, goal.GoalRevision, attempt, goal.WorkRole)
	if err == nil {
		return nil
	}
	log := a.logWith(job.op.operationID, job.op.traceID)
	writer, ok := a.goalUsage.(seam.GoalUsageUnallocatedWriter)
	if !ok {
		markErr := errors.New("goal usage writer cannot record unallocated attempts")
		log.Warn("message: goal usage not written; request not sent", "receipt", true,
			"effect", "the request is not sent; the turn ends with this cause", "decision_point", "goal_usage_membership",
			"goal_id", goal.GoalID, "goal_revision", goal.GoalRevision, "attempt_id", attempt, "work_role", goal.WorkRole,
			"cause_type", typedCauseType(err), "cause", err.Error(), "marker_cause", markErr.Error())
		return errors.Join(err, markErr)
	}
	if markErr := writer.RecordUnallocatedUsageAttempt(ctx, goal.GoalID, attempt, "goal_usage_attribution_failed"); markErr != nil {
		log.Warn("message: goal usage not written; request not sent", "receipt", true,
			"effect", "the request is not sent; the turn ends with this cause", "decision_point", "goal_usage_membership",
			"goal_id", goal.GoalID, "goal_revision", goal.GoalRevision, "attempt_id", attempt, "work_role", goal.WorkRole,
			"cause_type", typedCauseType(err), "cause", err.Error(), "marker_cause_type", typedCauseType(markErr), "marker_cause", markErr.Error())
		return errors.Join(err, markErr)
	}
	log.Warn("message: goal usage attribution failed; sending anyway", "receipt", true,
		"effect", "the request is sent; this attempt is not counted against the goal and its accounting reads partial",
		"decision_point", "goal_usage_membership", "accounting_marker", "unallocated",
		"goal_id", goal.GoalID, "goal_revision", goal.GoalRevision, "attempt_id", attempt, "work_role", goal.WorkRole,
		"cause_type", typedCauseType(err), "cause", err.Error())
	return nil
}

// recordUnallocatedGoalUsage tells each goal this operation's work belongs to,
// when its usage cannot be given to one of them, that the attempt is
// unallocated, so the goal's accounting reads partial and never complete. A
// mark that cannot be written returns its cause and the request is not sent.
func (a *Authority) recordUnallocatedGoalUsage(ctx context.Context, job *dispatchJob, attempt seam.OpaqueID) error {
	if len(job.op.goalUnallocated) == 0 {
		return nil
	}
	log := a.logWith(job.op.operationID, job.op.traceID)
	writer, ok := a.goalUsage.(seam.GoalUsageUnallocatedWriter)
	if !ok {
		err := errors.New("goal usage writer cannot record unallocated attempts")
		log.Warn("message: goal usage unallocated not recorded; request not sent", "receipt", true, "decision_point", "goal_usage_membership",
			"goal_ids", job.op.goalUnallocated, "attempt_id", attempt, "reason", job.op.goalUnallocatedReason, "cause", err.Error(),
			"effect", "the request is not sent; the turn ends with this cause")
		return err
	}
	for _, goalID := range job.op.goalUnallocated {
		if err := writer.RecordUnallocatedUsageAttempt(ctx, goalID, attempt, job.op.goalUnallocatedReason); err != nil {
			log.Warn("message: goal usage unallocated not recorded; request not sent", "receipt", true, "decision_point", "goal_usage_membership",
				"goal_id", goalID, "attempt_id", attempt, "reason", job.op.goalUnallocatedReason,
				"cause_type", typedCauseType(err), "cause", err.Error(),
				"effect", "the request is not sent; the turn ends with this cause")
			return err
		}
		log.Info("message: goal usage marked unallocated before dispatch", "receipt", true,
			"goal_id", goalID, "conversation_id", job.op.conversationID, "attempt_id", attempt, "reason", job.op.goalUnallocatedReason)
	}
	return nil
}

// goalAccountingFailure is the turn's failure when the goal's usage could not
// be written before the request: the request was not sent.
func goalAccountingFailure(job *dispatchJob, err error) seam.TypedError {
	return policyUnavailable("goal_usage_accounting",
		fmt.Sprintf("The goal's usage for conversation %s could not be written", job.cmd.ConversationID), err)
}
