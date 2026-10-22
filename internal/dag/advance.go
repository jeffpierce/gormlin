package dag

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Advance admits ready tasks one writer at a time. A child admission owns its
// own transaction, so a held sibling cannot roll back a successful sibling.
func (s *Store) Advance(ctx context.Context, runID seam.OpaqueID, limit int) (int, error) {
	if limit < 0 || limit > maxPage {
		return 0, invalid("advance_bounds", "DAG advance bound is invalid")
	}
	if limit == 0 {
		limit = 25
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, runID)
	if err != nil {
		return 0, err
	}
	ids, err := s.readyTaskIDs(ctx, runID, maxTasks)
	if err != nil {
		return 0, err
	}
	count := 0
	var firstErr error
	for _, id := range ids {
		if count >= limit {
			break
		}
		admitErr := s.admitOne(ctx, producer, runID, id)
		if admitErr == nil {
			count++
			continue
		}
		if holdErr := s.holdReadyTask(ctx, runID, id, admitErr); holdErr != nil && firstErr == nil {
			firstErr = holdErr
		}
		if firstErr == nil {
			firstErr = admitErr
		}
	}
	return count, firstErr
}

func (s *Store) readyTaskIDs(ctx context.Context, runID seam.OpaqueID, limit int) ([]seam.OpaqueID, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	cutoff := time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano)
	rows, err := tx.Query(ctx, "SELECT dag_tasks.task_id FROM dag_tasks JOIN dag_runs ON dag_runs.run_id=dag_tasks.run_id WHERE dag_tasks.run_id=? AND dag_runs.stop_requested=0 AND (dag_tasks.state='ready' OR (dag_tasks.state='held' AND NOT EXISTS(SELECT 1 FROM dag_attempts a WHERE a.task_id=dag_tasks.task_id) AND NOT EXISTS(SELECT 1 FROM dag_logs l WHERE l.run_id=dag_tasks.run_id AND l.task_id=dag_tasks.task_id AND l.event='task_held' AND l.created_at>?))) AND (dag_tasks.current_attempt_id IS NULL OR dag_tasks.current_attempt_id='') ORDER BY CASE dag_tasks.state WHEN 'ready' THEN 0 ELSE 1 END,dag_tasks.rowid LIMIT ?", string(runID), cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]seam.OpaqueID, 0, limit)
	for rows.Next() {
		var id seam.OpaqueID
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) admitOne(ctx context.Context, producer *conversation.WorkProducer, runID, taskID seam.OpaqueID) error {
	prepared, err := s.prepareTaskAdmission(ctx, producer, runID, taskID, false)
	if err != nil {
		return err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = s.admitTaskTx(ctx, tx, producer, runID, taskID, prepared); err != nil {
		return err
	}
	if _, err = s.bump(ctx, tx); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1,state='running' WHERE run_id=?", string(runID)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) holdReadyTask(ctx context.Context, runID, taskID seam.OpaqueID, cause error) error {
	reason := "admission_refused"
	var typedErr seam.TypedError
	if errors.As(cause, &typedErr) && typedErr.UnderlyingCause.Type != "" {
		reason = typedErr.UnderlyingCause.Type
	}
	reason = strings.TrimSpace(reason)
	if len(reason) > 128 {
		reason = reason[:128]
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state, current string
	if err = tx.QueryRow(ctx, "SELECT state,COALESCE(current_attempt_id,'') FROM dag_tasks WHERE task_id=? AND run_id=?", string(taskID), string(runID)).Scan(&state, &current); err != nil {
		return err
	}
	if (state != "ready" && state != "held") || current != "" {
		return tx.Commit()
	}
	var attempts int
	if err = tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_attempts WHERE task_id=?", string(taskID)).Scan(&attempts); err != nil {
		return err
	}
	if attempts > 0 {
		return tx.Commit()
	}
	var oldReason string
	if err = tx.QueryRow(ctx, "SELECT reason FROM dag_tasks WHERE task_id=?", string(taskID)).Scan(&oldReason); err != nil {
		return err
	}
	if state == "held" && oldReason == reason {
		return tx.Commit()
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_tasks SET state='held',reason=? WHERE task_id=? AND run_id=? AND state IN('ready','held') AND (current_attempt_id IS NULL OR current_attempt_id='')", reason, string(taskID), string(runID)); err != nil {
		return err
	}
	if err = s.appendLog(ctx, tx, runID, "task_held", string(taskID), "", reason); err != nil {
		return err
	}
	if _, err = s.refreshRunState(ctx, tx, runID); err != nil {
		return err
	}
	if _, err = s.bump(ctx, tx); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1 WHERE run_id=?", string(runID)); err != nil {
		return err
	}
	return tx.Commit()
}
