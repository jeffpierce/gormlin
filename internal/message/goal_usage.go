package message

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// attributeGoalUsage records a goal-bound operation's admitted attempt as the
// goal's usage at the revision the operation captured, before the request is
// sent. The captured snapshot decides membership, not the goal's current
// state: an operation that completed its goal still spends that goal's usage
// on its remaining requests. A new operation is captured only under an active
// goal, so it is not goal-bound after completion.
//
// A failed write refuses the request with ERR-GOAL-USAGE-UNRECORDED naming the
// store's cause, and settles the attempt as never sent so its policy
// reservation is released. It returns nil when nothing refused the request.
func (a *Authority) attributeGoalUsage(ctx context.Context, job *dispatchJob, attempt seam.OpaqueID) (*seam.TypedError, error) {
	goal := job.op.goalExecution
	if goal == nil || a.goalUsage == nil {
		return nil, nil
	}
	err := a.goalUsage.AttributeUsageAttempt(ctx, goal.GoalID, goal.GoalRevision, attempt, goal.WorkRole)
	if err == nil {
		return nil, nil
	}
	typed := goalUsageUnrecorded(err)
	a.logWith(job.op.operationID, job.op.traceID).Warn("message: goal usage attribution failed", "effect", "this attempt's usage is not attributed to the goal and the attempt is settled failed", "decision_point", "goal_usage_membership",
		"goal_id", goal.GoalID, "goal_revision", goal.GoalRevision, "attempt_id", attempt, "work_role", goal.WorkRole,
		"cause_type", typedCauseType(err), "cause", err.Error(), "error_code", typed.Code)
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if finishErr := a.usageStore.FinishAttempt(settle, attempt, seam.UsageAttemptResult{Outcome: string(seam.OutcomeFailed),
		FinishedAt: time.Now().UTC(), NoEffectQualified: true}); finishErr != nil {
		a.log.Error("message: usage finalization failed", "module", "usage", "operation_id", job.op.operationID, "attempt_id", attempt, "cause", finishErr)
		err = errors.Join(err, fmt.Errorf("usage finalization: %w", finishErr))
	}
	return &typed, err
}

// goalUsageUnrecorded is the refusal of a request whose goal usage membership
// did not write. Store errors carry structural causes (ids, paths, OS errors),
// never transcript or credential material.
func goalUsageUnrecorded(err error) seam.TypedError {
	return seam.TypedError{Code: seam.CodeGoalUsageUnrecorded, Phase: seam.PhaseCommit,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationOperatorAttention,
		CauseType: seam.RefusalDependencyUnavailable,
		Message:   "This request's usage could not be recorded for its goal, so the request was not sent.",
		UnderlyingCause: seam.UnderlyingCause{Source: "goals.usage_membership", Type: "goal_usage_membership_unrecorded",
			Reason: "goal_usage_membership_write_failed", Message: err.Error()}}
}
