package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) PendingCancels(ctx context.Context, runID seam.OpaqueID) ([]CancelWork, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, "SELECT command_id,run_id,task_id,attempt_id,work_origin_id FROM dag_cancels WHERE run_id=? AND response='' ORDER BY created_at", string(runID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CancelWork{}
	for rows.Next() {
		var c CancelWork
		if err = rows.Scan(&c.CommandID, &c.RunID, &c.TaskID, &c.AttemptID, &c.WorkOriginID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) RecordCancelResponse(ctx context.Context, runID, attemptID, commandID seam.OpaqueID, response string) error {
	switch response {
	case "stopped_before_admission", string(seam.CancelledBeforeStart), string(seam.CompletedBeforeCancel), string(seam.CancelEffectUncertain), string(seam.CancelNotFound):
	default:
		return invalid("cancel_response", "Cancellation response is not a qualified request outcome")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	if err = tx.QueryRow(ctx, "SELECT response FROM dag_cancels WHERE command_id=? AND run_id=? AND attempt_id=?", string(commandID), string(runID), string(attemptID)).Scan(&old); err != nil {
		return err
	}
	if old == response {
		return nil
	}
	if old != "" {
		return conflict("cancel_response_changed", "The cancellation request already has a recorded response")
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_cancels SET response=? WHERE command_id=?", response, string(commandID)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_attempts SET cancel_response=? WHERE attempt_id=?", response, string(attemptID)); err != nil {
		return err
	}
	if _, err = s.bump(ctx, tx); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1 WHERE run_id=?", string(runID)); err != nil {
		return err
	}
	if err = s.appendLog(ctx, tx, runID, "cancel_response", "", string(attemptID), response); err != nil {
		return err
	}
	return tx.Commit()
}
