package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordOperationContinuationFailure keeps a failed automatic continuation
// visible without changing the accepted operation or its original outcome.
func (s *Store) RecordOperationContinuationFailure(ctx context.Context, goal, operation seam.OpaqueID, cause string) error {
	if goal == "" || operation == "" || cause == "" {
		return fmt.Errorf("goals: exact goal operation and continuation failure required")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM goal_operation_snapshots WHERE goal_id=? AND operation_id=? AND work_role='primary'`, string(goal), string(operation)).Scan(&count); err != nil {
		return err
	}
	if count != 1 {
		return fmt.Errorf("goals: continuation failure operation has no exact primary goal snapshot")
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM goal_commands WHERE goal_id=? AND json_extract(receipt_json,'$.source_operation_id')=? AND json_extract(receipt_json,'$.action')=?`, string(goal), string(operation), string(seam.GoalBoundaryAction)).Scan(&count); err != nil {
		return err
	}
	var state seam.GoalState
	var revision uint64
	if err = tx.QueryRow(ctx, `SELECT state,revision FROM goals WHERE goal_id=?`, string(goal)).Scan(&state, &revision); err != nil {
		return err
	}
	if count != 0 || state != seam.GoalActive {
		return tx.Commit()
	}
	at := time.Now().UTC()
	observation := seam.GoalContinuationObservation{GoalID: goal, GoalRevision: revision, BoundaryOperationID: operation, ObservedAt: at}
	decision := seam.GoalContinuationDecision{GoalID: goal, GoalRevision: revision, RecordedAt: at}
	if err = s.recordBoundaryState(ctx, tx, observation, decision, seam.GoalBlocked, &seam.GoalBlocker{Kind: "continuation_failed", Cause: cause}); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.log.Warn("goal operation continuation failed", "module", "goals", "goal_id", goal, "operation_id", operation,
		"state", seam.GoalBlocked, "cause_type", "continuation_failed")
	return nil
}
