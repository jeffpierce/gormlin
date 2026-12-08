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
// A failed write is attribution only: the request is sent anyway, not counted
// against the goal (gormlin:189 #7, gormlin:199). The attempt is then marked
// unallocated on the goal, so its accounting reads partial and never
// complete while a request it should count is missing.
func (a *Authority) attributeGoalUsage(ctx context.Context, job *dispatchJob, attempt seam.OpaqueID) {
	goal := job.op.goalExecution
	if goal == nil {
		a.recordUnallocatedGoalUsage(ctx, job, attempt)
		return
	}
	if a.goalUsage == nil {
		return
	}
	err := a.goalUsage.AttributeUsageAttempt(ctx, goal.GoalID, goal.GoalRevision, attempt, goal.WorkRole)
	if err == nil {
		return
	}
	marked, markErr := "unallocated", error(nil)
	if writer, ok := a.goalUsage.(seam.GoalUsageUnallocatedWriter); !ok {
		marked = "not_marked"
	} else if markErr = writer.RecordUnallocatedUsageAttempt(ctx, goal.GoalID, attempt, "goal_usage_attribution_failed"); markErr != nil {
		marked = "not_marked"
	}
	effect := "the request is sent; this attempt is not counted against the goal and its accounting reads partial"
	if marked != "unallocated" {
		effect = "the request is sent; this attempt is not counted against the goal and its accounting may still read complete"
	}
	a.logWith(job.op.operationID, job.op.traceID).Warn("message: goal usage attribution failed; sending anyway", "receipt", true,
		"effect", effect, "decision_point", "goal_usage_membership", "accounting_marker", marked, "marker_cause", markErr,
		"goal_id", goal.GoalID, "goal_revision", goal.GoalRevision, "attempt_id", attempt, "work_role", goal.WorkRole,
		"cause_type", typedCauseType(err), "cause", err.Error())
}

// recordUnallocatedGoalUsage tells each goal this operation's work belongs to,
// when its usage cannot be given to one of them, that the attempt is
// unallocated, so the goal's accounting reads partial and never complete.
func (a *Authority) recordUnallocatedGoalUsage(ctx context.Context, job *dispatchJob, attempt seam.OpaqueID) {
	if len(job.op.goalUnallocated) == 0 {
		return
	}
	log := a.logWith(job.op.operationID, job.op.traceID)
	writer, ok := a.goalUsage.(seam.GoalUsageUnallocatedWriter)
	if !ok {
		log.Warn("message: goal usage unallocated not recorded", "receipt", true, "decision_point", "goal_usage_membership",
			"goal_ids", job.op.goalUnallocated, "attempt_id", attempt, "reason", job.op.goalUnallocatedReason,
			"cause", "goal usage writer cannot record unallocated attempts",
			"effect", "the request is sent; the goals' accounting does not show this attempt as unallocated")
		return
	}
	for _, goalID := range job.op.goalUnallocated {
		if err := writer.RecordUnallocatedUsageAttempt(ctx, goalID, attempt, job.op.goalUnallocatedReason); err != nil {
			log.Warn("message: goal usage unallocated not recorded", "receipt", true, "decision_point", "goal_usage_membership",
				"goal_id", goalID, "attempt_id", attempt, "reason", job.op.goalUnallocatedReason,
				"cause_type", typedCauseType(err), "cause", err.Error(),
				"effect", "the request is sent; this goal's accounting does not show this attempt as unallocated")
		}
	}
}
