package seam

import (
	"context"
	"time"
)

type GoalOperationState struct {
	Known      bool
	Terminal   bool
	State      string
	TerminalAt *time.Time
}

type GoalOperationStateReader interface {
	ReadGoalOperationState(context.Context, OpaqueID, OpaqueID) (GoalOperationState, error)
}
