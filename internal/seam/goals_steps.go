package seam

import (
	"context"
	"time"
)

// Bounds of the goal checklist and of the Jobs-run list carried on a goal view.
const (
	MaxGoalSteps     = 50
	MaxGoalStepChars = 200
	MaxGoalRuns      = 20
)

// GoalStepStatus is the closed set of step statuses.
type GoalStepStatus string

const (
	GoalStepPending    GoalStepStatus = "pending"
	GoalStepInProgress GoalStepStatus = "in_progress"
	GoalStepDone       GoalStepStatus = "done"
)

// GoalStep is one line of a goal's checklist.
type GoalStep struct {
	Text   string         `json:"text"`
	Status GoalStepStatus `json:"status"`
}

// GoalStepUpdate sets one existing step's status; Step is 1-based.
type GoalStepUpdate struct {
	Step   int            `json:"step"`
	Status GoalStepStatus `json:"status"`
}

// GoalRunRef is one Jobs run recorded for a goal (stamped at submission).
type GoalRunRef struct {
	RunID     OpaqueID  `json:"run_id"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

// GoalRunLister reads every Jobs run recorded for a goal, newest first, at
// most limit; more is true when older runs were left out.
type GoalRunLister interface {
	ListGoalRuns(ctx context.Context, goalID OpaqueID, limit int) (runs []GoalRunRef, more bool, err error)
}
