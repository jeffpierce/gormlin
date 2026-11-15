package seam

import "context"

// Job kinds a goal tag names, as the jobs home's envelope kinds.
const (
	GoalJobKindCommand          = "command"
	GoalJobKindDAG              = "dag"
	CodeGoalTagUnconfirmed Code = "ERR-GOAL-TAG-UNCONFIRMED"
)

// GoalJobTag asks to add one running job, a command job or a Jobs run, to a
// goal. It is a tag: the job keeps running as it was, and the goal waits for it
// and wakes on its result exactly as for work the goal started itself. JobID is
// the command job's job_id or the Jobs run's run_id; the host tells which.
type GoalJobTag struct {
	GoalID          OpaqueID
	JobID           OpaqueID
	PrincipalID     OpaqueID
	StandingAgentID OpaqueID
	// OperationID and ToolCallID are the accepted tool call that asked.
	OperationID OpaqueID
	ToolCallID  OpaqueID
	// Actor is GoalActorOperator when the operator tagged from the Jobs surface;
	// empty is the agent tool. The operator has no tool call, so ToolCallID is empty.
	Actor            GoalActor
	ObservedRevision uint64
}

// GoalJobTagReceipt is what a tag did. Outcome is "tagged" when this call
// added the job, or "already_tagged" when it already was the goal's work.
type GoalJobTagReceipt struct {
	GoalID       OpaqueID `json:"goal_id"`
	GoalRevision uint64   `json:"goal_revision"`
	JobID        OpaqueID `json:"job_id"`
	JobKind      string   `json:"job_kind"`
	JobAttemptID OpaqueID `json:"job_attempt_id,omitempty"`
	Outcome      string   `json:"outcome"`
	Effect       string   `json:"effect"`
}

// GoalJobTagger adds a running job to a goal.
type GoalJobTagger interface {
	TagGoalJob(context.Context, GoalJobTag) (GoalJobTagReceipt, error)
}

// GoalRunTag stamps a goal on a running Jobs run: the same stamp a run
// submitted under the goal carries from its submission.
type GoalRunTag struct {
	RunID        OpaqueID
	GoalID       OpaqueID
	GoalRevision uint64
	PrincipalID  OpaqueID
	OperationID  OpaqueID
}

// GoalRunTagResult says whether a run with that id is visible to the
// principal and whether the stamp was added by this call.
type GoalRunTagResult struct {
	Found bool
	Added bool
}

// GoalRunTagger is the Jobs store's side of a goal tag.
type GoalRunTagger interface {
	TagRunToGoal(context.Context, GoalRunTag) (GoalRunTagResult, error)
}

// GoalChoiceLister lists the principal's active goals for the operator's picker.
type GoalChoiceLister interface {
	ActiveGoalChoices(context.Context, OpaqueID) ([]JobGoalChoice, error)
}
