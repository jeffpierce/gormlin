package seam

import (
	"context"
	"time"
)

// GoalAcceptedWorkQuery asks the conversation authority for durable accepted
// provider operations across this exact goal target chain since creation. The
// goal's place in the chain is its start marker (StartToken) or, without one,
// the conversation generation of Target.Original, never a wall-clock time.
type GoalAcceptedWorkQuery struct {
	GoalID     OpaqueID   `json:"goal_id"`
	Target     GoalTarget `json:"target"`
	StartToken OpaqueID   `json:"start_token,omitempty"`
}

// GoalAcceptedWorkHistory is complete only when the exact target chain and all
// accepted-operation rows were observed from the conversation authority.
type GoalAcceptedWorkHistory struct {
	Complete               bool      `json:"complete"`
	AcceptedOperationCount uint64    `json:"accepted_operation_count"`
	ObservedAt             time.Time `json:"observed_at"`
	Reason                 string    `json:"reason,omitempty"`
}

// GoalAcceptedWorkReader is an optional extension implemented by the
// canonical conversation operation-state reader.
type GoalAcceptedWorkReader interface {
	ReadGoalAcceptedWork(context.Context, GoalAcceptedWorkQuery) (GoalAcceptedWorkHistory, error)
}

// GoalAcceptedWorkStarter orders the goal file save with accepted admissions.
// commit is called exactly once; an empty token means the goal may be saved,
// but its historical accepted-work coverage cannot be proven.
type GoalAcceptedWorkStarter interface {
	WithGoalAcceptedWorkStart(context.Context, OpaqueID, ConversationCoordinate, func(OpaqueID) error) error
}
