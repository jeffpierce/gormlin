package seam

import "context"

// CauseInterruptedBySteer is the cause of an operation a steer cut.
const CauseInterruptedBySteer = "interrupted_by_steer"

// CutBySteer reports a turn a steer ended: cancelled, and yet not the
// end of its task.
func CutBySteer(outcome Outcome, cause *TypedError) bool {
	return outcome == OutcomeCancelled && cause != nil && cause.UnderlyingCause.Type == CauseInterruptedBySteer
}

// CauseTaskOver is the cause of a steer refused because its Jobs attempt is
// over: no turn of the task will come to carry its text.
const CauseTaskOver = "jobs_task_over"

// CauseSteerNotAllowed is the cause of a steer refused because its sender may
// not steer that operation.
const CauseSteerNotAllowed = "steer_not_allowed"

// TaskSteer is what the Jobs authority says about a steer for an attempt.
type TaskSteer struct {
	// Over says why no turn of the attempt can carry the text any more; it is
	// empty while the task is open.
	Over string
	// WithdrawnHold is the task_hold the steer withdrew.
	WithdrawnHold *WithdrawnHold
}

// WithdrawnHold is a worker's open question that a steer closed
// without an answer.
type WithdrawnHold struct {
	HoldID   OpaqueID `json:"hold_id"`
	Question string   `json:"question"`
}

// TaskSteerOwner is the Jobs authority's side of a steer for its worker.
type TaskSteerOwner interface {
	// SteerTask reports whether the origin's attempt can still take a steer.
	// withdrawnBy names who interrupts it: the attempt's open hold is then
	// withdrawn in the same step. Empty only asks.
	SteerTask(ctx context.Context, origin OpaqueID, withdrawnBy string) (TaskSteer, error)
}

// IsAgentSteer reports an agent's correction for a worker, as opposed to an
// agent's message or a child result.
func (item InboxItem) IsAgentSteer() bool {
	return item.Origin == InboxOriginAgent && item.AgentMessage == nil && item.ChildResult == nil
}
