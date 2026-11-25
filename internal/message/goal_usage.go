package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// attributeGoalUsage records a goal-bound operation's admitted attempt as the
// goal's usage at the revision the operation captured, before the request is
// sent. The captured snapshot decides membership, not the goal's current
// state: an operation that completed its goal still spends that goal's usage
// on its remaining requests. A new operation is captured only under an active
// goal, so it is not goal-bound after completion.
//
// A failed write is attribution only: it is logged with the store's cause and
// the request is sent anyway, not counted against the goal (gormlin:189 #7,
// gormlin:199).
func (a *Authority) attributeGoalUsage(ctx context.Context, job *dispatchJob, attempt seam.OpaqueID) {
	goal := job.op.goalExecution
	if goal == nil || a.goalUsage == nil {
		return
	}
	err := a.goalUsage.AttributeUsageAttempt(ctx, goal.GoalID, goal.GoalRevision, attempt, goal.WorkRole)
	if err == nil {
		return
	}
	a.logWith(job.op.operationID, job.op.traceID).Warn("message: goal usage attribution failed; sending anyway", "receipt", true,
		"effect", "the request is sent; this attempt's usage is not counted against the goal", "decision_point", "goal_usage_membership",
		"goal_id", goal.GoalID, "goal_revision", goal.GoalRevision, "attempt_id", attempt, "work_role", goal.WorkRole,
		"cause_type", typedCauseType(err), "cause", err.Error())
}
