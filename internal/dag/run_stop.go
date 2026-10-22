package dag

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateRunStopShape(cmd seam.DAGTaskCommand) error {
	if cmd.ExpectedRunRevision <= 0 {
		return invalid("run_revision_missing", "Selected-run Stop requires the current run revision.")
	}
	if cmd.TaskID != "" || cmd.ExpectedAttemptID != "" {
		return invalid("run_stop_task_scope", "Selected-run Stop cannot include a task or attempt target.")
	}
	if cmd.Recovery != nil || cmd.AcknowledgeUnknownOutcome || cmd.NativeAbandonReceiptID != "" || cmd.OrphanReleaseReceiptID != "" || cmd.ExpectedSourceOperationID != "" {
		return invalid("run_stop_recovery_scope", "Selected-run Stop cannot include recovery coordinates.")
	}
	return nil
}

func validateTaskControlShape(cmd seam.DAGTaskCommand) error {
	if cmd.ExpectedRunRevision != 0 {
		return invalid("task_run_revision", "Task cancel and retry do not accept a run revision.")
	}
	return nil
}

func runStopRequested(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, runID seam.OpaqueID) (bool, error) {
	var requested int
	if err := q.QueryRow(ctx, "SELECT stop_requested FROM dag_runs WHERE run_id=?", string(runID)).Scan(&requested); err != nil {
		return false, err
	}
	return requested != 0, nil
}

func requireRunAdmissionOpenTx(ctx context.Context, tx *ledger.WriteTx, runID seam.OpaqueID) error {
	requested, err := runStopRequested(ctx, tx, runID)
	if err != nil {
		return err
	}
	if requested {
		return held("run_stop_requested", "The DAG run has a durable Stop fence; no new attempt may be admitted.")
	}
	return nil
}

func (s *Store) stopRun(ctx context.Context, cmd seam.DAGTaskCommand, requestDigest string) (out seam.DAGMutation, err error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if replay, found, replayErr := s.controlReplay(ctx, tx, cmd, requestDigest); replayErr != nil || found {
		return replay, replayErr
	}
	if err = s.conversations.ValidateEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return out, err
	}
	var principal, state string
	var currentRevision int64
	var stopRequested int
	if err = tx.QueryRow(ctx, "SELECT principal_id,state,revision,stop_requested FROM dag_runs WHERE run_id=?", string(cmd.RunID)).Scan(&principal, &state, &currentRevision, &stopRequested); err != nil {
		return out, err
	}
	if principal != string(cmd.Endpoint.PrincipalID) {
		return out, invalid("principal_scope", "DAG Stop principal does not match this run.")
	}
	if stopRequested != 0 {
		return out, held("run_stop_requested", "A Stop fence is already recorded for this run.")
	}
	if state == "completed" || state == "failed" || state == "cancelled" {
		return out, held("run_terminal", "The selected DAG run already has a terminal outcome.")
	}
	var nonterminal int
	if err = tx.QueryRow(ctx, "SELECT COUNT(*) FROM dag_tasks WHERE run_id=? AND state NOT IN('completed','failed','cancelled')", string(cmd.RunID)).Scan(&nonterminal); err != nil {
		return out, err
	}
	if nonterminal == 0 {
		return out, held("run_terminal", "The selected DAG run already has only terminal task outcomes.")
	}
	if currentRevision != cmd.ExpectedRunRevision {
		return out, typed(seam.CodeGenerationStale, seam.PhaseValidation, "run_revision_stale", "The selected DAG run changed; refresh before issuing Stop.")
	}
	result, err := tx.Exec(ctx, "UPDATE dag_runs SET stop_requested=1,stop_command_id=? WHERE run_id=? AND stop_requested=0 AND revision=?", string(cmd.CommandID), string(cmd.RunID), cmd.ExpectedRunRevision)
	if err != nil {
		return out, err
	}
	if affected, er := result.RowsAffected(); er != nil {
		return out, er
	} else if affected != 1 {
		return out, typed(seam.CodeGenerationStale, seam.PhaseValidation, "run_revision_race", "The selected DAG run changed before Stop was admitted.")
	}
	if _, err = tx.Exec(ctx, `UPDATE dag_tasks SET state='cancelled',reason='run_stopped_before_admission'
WHERE run_id=? AND (current_attempt_id IS NULL OR current_attempt_id='')
AND state NOT IN('completed','failed','cancelled')`, string(cmd.RunID)); err != nil {
		return out, err
	}
	if err = s.queueRunStopCancels(ctx, tx, cmd); err != nil {
		return out, err
	}
	if _, err = s.refreshRunState(ctx, tx, cmd.RunID); err != nil {
		return out, err
	}
	receiptID := seam.NewOpaqueID()
	if err = s.appendLog(ctx, tx, cmd.RunID, "run_stop_requested", "", "", "run_stop_fence"); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `UPDATE dag_logs SET command_id=?,receipt_id=? WHERE run_id=? AND sequence=(SELECT MAX(sequence) FROM dag_logs WHERE run_id=?)`, string(cmd.CommandID), string(receiptID), string(cmd.RunID), string(cmd.RunID)); err != nil {
		return out, err
	}
	catRevision, err := s.bump(ctx, tx)
	if err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1 WHERE run_id=?", string(cmd.RunID)); err != nil {
		return out, err
	}
	out = seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: receiptID, RunID: cmd.RunID, Revision: catRevision, Disposition: "stop_requested"}
	if err = s.storeCommand(ctx, tx, cmd.Endpoint.PrincipalID, cmd.CommandID, requestDigest, out); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("DAG run Stop admitted", "module", "dag", "receipt", true, "run_id", out.RunID, "command_id", out.CommandID, "receipt_id", out.ReceiptID, "disposition", out.Disposition, "catalog_revision", out.Revision)
	return out, nil
}

func (s *Store) queueRunStopCancels(ctx context.Context, tx *ledger.WriteTx, cmd seam.DAGTaskCommand) error {
	rows, err := tx.Query(ctx, `SELECT t.task_id,a.attempt_id,a.work_origin_id,a.cancel_requested
FROM dag_tasks t JOIN dag_attempts a ON a.attempt_id=t.current_attempt_id
WHERE t.run_id=? AND a.state NOT IN('completed','failed','cancelled')`, string(cmd.RunID))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var taskID, attemptID, origin string
		var requested int
		if err = rows.Scan(&taskID, &attemptID, &origin, &requested); err != nil {
			return err
		}
		if requested == 0 {
			if _, err = tx.Exec(ctx, "UPDATE dag_attempts SET cancel_requested=1 WHERE attempt_id=? AND cancel_requested=0", attemptID); err != nil {
				return err
			}
		}
		var existing string
		err = tx.QueryRow(ctx, "SELECT command_id FROM dag_cancels WHERE attempt_id=? ORDER BY created_at LIMIT 1", attemptID).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err = tx.Exec(ctx, `INSERT INTO dag_cancels(command_id,run_id,task_id,attempt_id,work_origin_id,created_at) VALUES(?,?,?,?,?,?)`, string(seam.NewOpaqueID()), string(cmd.RunID), taskID, attemptID, origin, now()); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	return rows.Err()
}
