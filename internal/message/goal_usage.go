package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// attributeGoalUsage records a goal-bound operation's admitted attempt as the
// goal's usage at the revision the operation captured, before the request is
// sent. The captured snapshot decides membership, not the goal's current
// state: an operation that completed its goal still spends that goal's usage
// on its remaining requests. A new operation is captured only under an active
// goal, so it is not goal-bound after completion.
//
// Ordinary membership is batched. If that write fails, persist an
// unallocated mark before sending so the goal's coverage reads partial.
func (a *Authority) attributeGoalUsage(ctx context.Context, job *dispatchJob, attempt seam.OpaqueID) error {
	goal := job.op.goalExecution
	role, _, _ := goalWorkAttribution(job.cmd.Origin)
	wakes, available := a.goalExecutions.(seam.GoalChildWakeAuthority)
	if role == "primary" && available && (goal == nil || goal.WorkRole == "delegated") {
		owners, err := wakes.GoalChildConversationGoals(job.op.conversationID)
		if err != nil {
			if goal == nil && a.directOperatorInput(job) {
				a.logWith(job.op.operationID, job.op.traceID).Warn("message: child usage lookup unavailable for operator input", "receipt", true,
					"conversation_id", job.op.conversationID, "attempt_id", attempt, "cause", err)
				return nil
			}
			return err
		}
		if len(owners) > 1 || len(owners) == 1 && (goal == nil || goal.GoalID != owners[0]) {
			cause := "child_goal_capture_unavailable"
			if len(owners) > 1 {
				cause = "child_conversation_ambiguous"
			}
			log := a.logWith(job.op.operationID, job.op.traceID)
			var recorded []seam.OpaqueID
			for _, id := range owners {
				if err := wakes.RecordUnallocatedUsageAttempt(ctx, id, attempt, cause); err != nil {
					if !a.directOperatorInput(job) {
						return err
					}
					log.Warn("message: child usage attribution gap for operator input", "receipt", true,
						"conversation_id", job.op.conversationID, "goal_id", id, "attempt_id", attempt,
						"attribution_cause", cause, "cause", err)
					continue
				}
				recorded = append(recorded, id)
			}
			if len(recorded) > 0 {
				log.Info("message: child usage recorded without goal membership",
					"receipt", true, "conversation_id", job.op.conversationID, "goal_ids", recorded, "attempt_id", attempt, "cause", cause)
			}
			return nil
		}
	}
	if role == "primary" && goal != nil && goal.WorkRole == "delegated" {
		if !available {
			return errors.New("durable child usage writer unavailable")
		}
		if err := wakes.AttributeWokenChildUsage(ctx, *goal, attempt); err != nil {
			return err
		}
		a.logWith(job.op.operationID, job.op.traceID).Info("message: woken child usage attributed", "receipt", true,
			"goal_id", goal.GoalID, "conversation_id", job.op.conversationID, "attempt_id", attempt, "cause", "durable_membership")
		return nil
	}
	if goal == nil || a.goalUsage == nil {
		return nil
	}
	err := a.goalUsage.AttributeUsageAttempt(ctx, goal.GoalID, goal.GoalRevision, attempt, goal.WorkRole)
	if err == nil {
		return nil
	}
	writer, ok := a.goalUsage.(interface {
		RecordUnallocatedUsageAttempt(context.Context, seam.OpaqueID, seam.OpaqueID, string) error
	})
	if !ok {
		return errors.Join(err, errors.New("goal usage writer cannot record unallocated attempts"))
	}
	if markErr := writer.RecordUnallocatedUsageAttempt(ctx, goal.GoalID, attempt, "goal_usage_attribution_failed"); markErr != nil {
		return errors.Join(err, markErr)
	}
	a.logWith(job.op.operationID, job.op.traceID).Warn("message: goal usage attribution recorded as unallocated", "receipt", true,
		"effect", "the request is sent with partial goal coverage", "decision_point", "goal_usage_membership",
		"goal_id", goal.GoalID, "goal_revision", goal.GoalRevision, "attempt_id", attempt, "work_role", goal.WorkRole,
		"cause_type", typedCauseType(err), "cause", err.Error())
	return nil
}
