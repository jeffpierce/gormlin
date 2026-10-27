package conversation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadGoalOperationState reads only the retained operation state of this
// conversation store. No live activity is treated as terminal.
func (s *Store) ReadGoalOperationState(ctx context.Context, principal, operation seam.OpaqueID) (seam.GoalOperationState, error) {
	if s == nil || principal == "" || operation == "" {
		return seam.GoalOperationState{}, nil
	}
	owner, err := joinPrincipalID(ctx)
	if err != nil {
		return seam.GoalOperationState{}, err
	}
	if owner != principal {
		return seam.GoalOperationState{}, nil
	}
	state, terminalAt, known, err := joinOperationState(ctx, operation)
	if err != nil {
		return seam.GoalOperationState{}, err
	}
	if !known {
		return seam.GoalOperationState{}, nil
	}
	result := seam.GoalOperationState{Known: true, State: state}
	if terminalAt != nil {
		result.TerminalAt = terminalAt
		result.Terminal = terminalOutcome(state)
	}
	return result, nil
}

func terminalOutcome(state string) bool {
	switch seam.Outcome(state) {
	case seam.OutcomeCompleted, seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeHeld, seam.OutcomeUncertain:
		return true
	default:
		return false
	}
}

var _ seam.GoalOperationStateReader = (*Store)(nil)
