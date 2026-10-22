package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) appendLog(ctx context.Context, tx *ledger.WriteTx, runID seam.OpaqueID, event, task, attempt, reason string) error {
	return s.appendObservedLog(ctx, tx, runID, event, task, attempt, reason, "")
}

// outcome belongs to this transition's qualified observation. It is never
// reconstructed from a task's later state or a cancellation acknowledgement.
func (s *Store) appendObservedLog(ctx context.Context, tx *ledger.WriteTx, runID seam.OpaqueID, event, task, attempt, reason string, outcome seam.Outcome) error {
	var n int64
	if err := tx.QueryRow(ctx, "SELECT COALESCE(MAX(sequence),0)+1 FROM dag_logs WHERE run_id=?", string(runID)).Scan(&n); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO dag_logs(run_id,sequence,task_id,attempt_id,event,reason,created_at,outcome) VALUES(?,?,?,?,?,?,?,?)", string(runID), n, task, attempt, event, reason, now(), string(outcome)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "DELETE FROM dag_logs WHERE run_id=? AND sequence<=? AND (SELECT COUNT(*) FROM dag_logs WHERE run_id=?)>?", string(runID), n-maxLogs, string(runID), maxLogs)
	return err
}
