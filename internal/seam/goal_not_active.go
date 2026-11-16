package seam

import (
	"errors"
	"fmt"
	"strings"
)

// CauseGoalNotActive is the underlying cause of child work refused because its
// goal is not active (paused, blocked, out of budget, stopped or completed).
// The cause's Reason is the goal's state and its Message is the goal id. Jobs
// starts such work again when the goal is active.
const CauseGoalNotActive = "goal_not_active"

// GoalNotActiveRefusal refuses new child work of a goal that is not active.
func GoalNotActiveRefusal(goalID OpaqueID, state GoalState) TypedError {
	return TypedError{Code: CodeJobConflict, Phase: PhaseValidation, Retryability: RetryNever,
		Fallback: FallbackNotApplicable, Resumption: ResumptionNone, Presentation: PresentationUserAction,
		Message:         fmt.Sprintf("goals: goal is %s; new child work is not admitted until it is resumed", state),
		UnderlyingCause: UnderlyingCause{Source: "internal/goals", Type: CauseGoalNotActive, Reason: string(state), Message: string(goalID)}}
}

// GoalNotActiveHold is the held outcome of a provider request whose goal is not
// active: nothing was sent, and the work waits for the goal to be resumed.
func GoalNotActiveHold(goalID OpaqueID, state GoalState) TypedError {
	return TypedError{Code: CodePolicyUnavailable, Phase: PhaseValidation,
		Retryability: RetryExplicitPolicyOnly, Fallback: FallbackNever,
		Resumption: ResumptionManual, Presentation: PresentationOperatorAttention,
		Message:         "Waiting for the goal to be resumed.",
		UnderlyingCause: UnderlyingCause{Source: "internal/goals", Type: CauseGoalNotActive, Reason: string(state), Message: string(goalID)}}
}

// GoalNotActiveOf reports the goal and its state when err is a refusal or hold
// made because the goal was not active.
func GoalNotActiveOf(err error) (OpaqueID, GoalState, bool) {
	var typed TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != CauseGoalNotActive {
		return "", "", false
	}
	return OpaqueID(typed.UnderlyingCause.Message), GoalState(typed.UnderlyingCause.Reason), true
}

// GoalNotActiveReason reports whether a projected reason, the typed code and
// cause as Jobs records a result ("ERR-POLICY-UNAVAILABLE: goal_not_active"),
// is that hold.
func GoalNotActiveReason(reason string) bool {
	return reason == CauseGoalNotActive || strings.HasSuffix(reason, ": "+CauseGoalNotActive)
}
