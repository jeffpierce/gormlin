package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcileWorkerHoldsTx only consumes qualified rows already retained in the
// DAG result ledger. It never manufactures an outcome from a dead worker.
func (s *Store) reconcileWorkerHoldsTx(ctx context.Context, tx *ledger.WriteTx, producer *conversation.WorkProducer, runID seam.OpaqueID) (bool, error) {
	rows, err := tx.Query(ctx, "SELECT hold_id,task_id,attempt_id,state,generation FROM dag_holds WHERE run_id=? AND state IN('open','ruled','cancel_requested')", string(runID))
	if err != nil {
		return false, err
	}
	type item struct {
		hold, task, attempt, state string
		generation                 int64
	}
	var holds []item
	for rows.Next() {
		var h item
		if err = rows.Scan(&h.hold, &h.task, &h.attempt, &h.state, &h.generation); err != nil {
			rows.Close()
			return false, err
		}
		holds = append(holds, h)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return false, err
	}
	changed := false
	for _, h := range holds {
		latest, err := s.effectiveAttemptTx(ctx, tx, producer, runID, seam.OpaqueID(h.task), seam.OpaqueID(h.attempt))
		if err != nil {
			return false, err
		}
		if latest.ResultID == "" {
			continue
		}
		outcome := string(latest.Outcome)
		state := outcome
		if state != "completed" && state != "failed" && state != "cancelled" && state != "interrupted" {
			continue
		}
		if _, err = tx.Exec(ctx, "UPDATE dag_holds SET state=?,generation=generation+1,updated_at=? WHERE hold_id=? AND generation=? AND state IN('open','ruled','cancel_requested')", state, now(), h.hold, h.generation); err != nil {
			return false, err
		}
		if err = s.appendLog(ctx, tx, runID, "worker_hold_settled", h.task, h.attempt, state); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}
