package conversation

import (
	"context"
	"database/sql"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadGoalOperationState reads only the durable operation receipt owned by
// this conversation store. No live in-memory activity is treated as terminal.
func (s *Store) ReadGoalOperationState(ctx context.Context, principal, operation seam.OpaqueID) (seam.GoalOperationState, error) {
	if s == nil || s.ledger == nil || principal == "" || operation == "" {
		return seam.GoalOperationState{}, nil
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalOperationState{}, err
	}
	defer tx.Close()
	var owner string
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&owner); err != nil {
		return seam.GoalOperationState{}, err
	}
	if owner != string(principal) {
		return seam.GoalOperationState{}, nil
	}
	var state string
	var terminalAt sql.NullString
	err = tx.QueryRow(ctx, `SELECT state,terminal_at FROM operations WHERE operation_id=?`, string(operation)).Scan(&state, &terminalAt)
	if err == sql.ErrNoRows {
		return seam.GoalOperationState{}, nil
	}
	if err != nil {
		return seam.GoalOperationState{}, err
	}
	result := seam.GoalOperationState{Known: true, State: state}
	if terminalAt.Valid {
		if at, parseErr := time.Parse(time.RFC3339Nano, terminalAt.String); parseErr == nil {
			result.TerminalAt = &at
			result.Terminal = terminalOutcome(state)
		}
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
