package seam

import (
	"context"
	"time"
)

// GoalAcceptedWorkQuery asks the conversation authority for durable accepted
// provider operations across this exact goal target chain since creation.
type GoalAcceptedWorkQuery struct {
	GoalID      OpaqueID   `json:"goal_id"`
	PrincipalID OpaqueID   `json:"principal_id"`
	Target      GoalTarget `json:"target"`
	CreatedAt   time.Time  `json:"created_at"`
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
