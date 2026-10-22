package seam

import "errors"

// GoalCommandOutcome preserves a saved immutable receipt when a later host
// effect fails. FollowUpFailure describes this response, not a rewritten receipt.
type GoalCommandOutcome struct {
	GoalReceipt
	FollowUpFailure *GoalFollowUpFailure `json:"follow_up_failure,omitempty"`
}

type GoalFollowUpFailure struct {
	Code  Code   `json:"code"`
	Cause string `json:"cause"`
}

func NewGoalCommandOutcome(receipt GoalReceipt, err error) GoalCommandOutcome {
	out := GoalCommandOutcome{GoalReceipt: receipt}
	if err == nil {
		return out
	}
	code := CodeRouteUnavailable
	var typed TypedError
	if errors.As(err, &typed) {
		code = typed.Code
	}
	out.FollowUpFailure = &GoalFollowUpFailure{Code: code, Cause: err.Error()}
	return out
}
