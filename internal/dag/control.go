package dag

import (
	"context"
	"database/sql"
	"strings"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ControlDAG(ctx context.Context, cmd seam.DAGTaskCommand) (out seam.DAGMutation, err error) {
	if cmd.Action != "cancel" && cmd.Action != "retry" && cmd.Action != "stop_run" {
		return out, invalid("action", "DAG control action is unsupported")
	}
	ids := []seam.OpaqueID{cmd.CommandID, cmd.RunID}
	if cmd.Action != "stop_run" {
		ids = append(ids, cmd.TaskID, cmd.ExpectedAttemptID)
	}
	for _, id := range ids {
		if strings.TrimSpace(string(id)) == "" || len(id) > 512 {
			return out, invalid("identity", "DAG control identity is incomplete or oversized")
		}
	}
	if cmd.Action == "stop_run" {
		if err = validateRunStopShape(cmd); err != nil {
			return out, err
		}
	} else if err = validateTaskControlShape(cmd); err != nil {
		return out, err
	}
	if cmd.Recovery != nil {
		if _, err = s.qualifyRecoveryCommand(ctx, cmd); err != nil {
			return out, err
		}
	}
	d, err := controlDigest(cmd)
	if err != nil {
		return out, err
	}
	// Replay reads the original receipt before mutable resource checks.
	read, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	out, found, err := s.controlReplay(ctx, read, cmd, d)
	read.Close()
	if err != nil || found {
		return out, err
	}
	if cmd.Action == "stop_run" {
		return s.stopRun(ctx, cmd, d)
	}
	if err = validateNativeRetryShape(cmd); err != nil {
		return out, err
	}
	if err = validateOrdinaryRetryShape(cmd); err != nil {
		return out, err
	}
	producer, _, err := s.OpenWorkProducer(ctx, s.lifetime, cmd.RunID)
	if err != nil {
		return out, err
	}
	var prepared preparedTaskAdmission
	if cmd.Action == "retry" {
		prepared, err = s.prepareTaskAdmission(ctx, producer, cmd.RunID, cmd.TaskID, true)
		if err != nil {
			return out, err
		}
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out, found, err = s.controlReplay(ctx, tx, cmd, d)
	if err != nil || found {
		return out, err
	}
	if err = s.conversations.ValidateEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return out, err
	}
	if cmd.Recovery != nil {
		endpoint, recoveryErr := s.validateRecoveryTx(ctx, tx, *cmd.Recovery, true)
		if recoveryErr != nil {
			return out, recoveryErr
		}
		if endpoint != cmd.Endpoint {
			return out, invalid("recovery_endpoint", "The durable recovery actor endpoint changed before the DAG effect.")
		}
	}
	var principal string
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM dag_runs WHERE run_id=?", string(cmd.RunID)).Scan(&principal); err != nil {
		return out, err
	}
	if principal != string(cmd.Endpoint.PrincipalID) {
		return out, invalid("principal_scope", "DAG control principal does not match this run")
	}
	var current sql.NullString
	if err = tx.QueryRow(ctx, "SELECT current_attempt_id FROM dag_tasks WHERE task_id=? AND run_id=?", string(cmd.TaskID), string(cmd.RunID)).Scan(&current); err != nil {
		return out, err
	}
	if !current.Valid || current.String != string(cmd.ExpectedAttemptID) {
		return out, typed(seam.CodeGenerationStale, seam.PhaseValidation, "attempt_stale", "The selected DAG attempt is stale. Refresh its current attempt.")
	}
	var state, origin string
	var cancelRequested bool
	if err = tx.QueryRow(ctx, "SELECT state,work_origin_id,cancel_requested FROM dag_attempts WHERE attempt_id=? AND task_id=?", string(cmd.ExpectedAttemptID), string(cmd.TaskID)).Scan(&state, &origin, &cancelRequested); err != nil {
		return out, err
	}
	if cmd.Action == "cancel" {
		if state == "completed" || state == "failed" || state == "cancelled" {
			return out, held("cancel_terminal", "The selected DAG attempt already has a terminal outcome")
		}
		if cancelRequested {
			return out, held("cancel_requested", "Cancellation was already requested. Refresh the saved outcome.")
		}
		if _, err = tx.Exec(ctx, "UPDATE dag_attempts SET cancel_requested=1 WHERE attempt_id=?", string(cmd.ExpectedAttemptID)); err != nil {
			return out, err
		}
		if _, err = tx.Exec(ctx, "INSERT INTO dag_cancels(command_id,run_id,task_id,attempt_id,work_origin_id,created_at) VALUES(?,?,?,?,?,?)", string(cmd.CommandID), string(cmd.RunID), string(cmd.TaskID), string(cmd.ExpectedAttemptID), origin, now()); err != nil {
			return out, err
		}
		if err = s.appendLog(ctx, tx, cmd.RunID, "cancel_requested", string(cmd.TaskID), string(cmd.ExpectedAttemptID), ""); err != nil {
			return out, err
		}
		out = seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, AttemptID: cmd.ExpectedAttemptID, Disposition: "cancel_requested"}
	} else {
		if err = s.qualifyRetry(ctx, tx, producer, cmd, seam.OpaqueID(origin)); err != nil {
			return out, err
		}
		if _, err = tx.Exec(ctx, "UPDATE dag_tasks SET current_attempt_id=NULL,state='ready',reason='' WHERE task_id=?", string(cmd.TaskID)); err != nil {
			return out, err
		}
		attempt, admitErr := s.admitTaskTx(ctx, tx, producer, cmd.RunID, cmd.TaskID, prepared)
		if admitErr != nil {
			return out, admitErr
		}
		if _, err = tx.Exec(ctx, "UPDATE dag_runs SET state='running' WHERE run_id=?", string(cmd.RunID)); err != nil {
			return out, err
		}
		out = seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, AttemptID: attempt.AttemptID, Disposition: "retried"}
		out.NativeAbandonRetry = nativeRetryReceipt(cmd)
		out.OrdinaryOrphanRetry = ordinaryRetryReceipt(cmd)
	}
	out.Revision, err = s.bump(ctx, tx)
	if err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1 WHERE run_id=?", string(cmd.RunID)); err != nil {
		return out, err
	}
	if err = s.storeCommand(ctx, tx, cmd.Endpoint.PrincipalID, cmd.CommandID, d, out); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("DAG control committed", "module", "conversation", "receipt", true, "run_id", out.RunID, "task_id", out.TaskID, "attempt_id", out.AttemptID, "command_id", out.CommandID, "receipt_id", out.ReceiptID, "disposition", out.Disposition, "catalog_revision", out.Revision)
	return out, nil
}

type commandReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

func (s *Store) controlReplay(ctx context.Context, q commandReader, cmd seam.DAGTaskCommand, d string) (seam.DAGMutation, bool, error) {
	var out seam.DAGMutation
	var principal string
	if err := q.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&principal); err != nil {
		return out, false, err
	}
	if principal != string(cmd.Endpoint.PrincipalID) {
		return out, false, invalid("principal_scope", "DAG command principal is not the persistent principal")
	}
	var savedPrincipal, previous, raw string
	err := q.QueryRow(ctx, "SELECT principal_id,request_digest,mutation_json FROM dag_commands WHERE command_id=?", string(cmd.CommandID)).Scan(&savedPrincipal, &previous, &raw)
	if sqlNoRows(err) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	if savedPrincipal != principal || previous != d {
		return out, true, conflict("command_changed", "The DAG command identity already names a different request")
	}
	out, err = scanMutation(raw)
	out.Replayed = true
	return out, true, err
}

func (s *Store) qualifyRetry(ctx context.Context, tx *ledger.WriteTx, p *conversation.WorkProducer, cmd seam.DAGTaskCommand, origin seam.OpaqueID) error {
	if err := requireRunAdmissionOpenTx(ctx, tx, cmd.RunID); err != nil {
		return err
	}
	observation, err := s.effectiveAttemptTx(ctx, tx, p, cmd.RunID, cmd.TaskID, cmd.ExpectedAttemptID)
	if err != nil {
		return err
	}
	if observation.Outcome != seam.OutcomeFailed && observation.Outcome != seam.OutcomeCancelled &&
		observation.Source.Kind != "native_local_abandon" && observation.Source.Kind != "ordinary_local_abandon" {
		return held("retry_source", "Retry requires a current source-backed failed or cancelled outcome")
	}
	invocation, err := retrySelectedInvocationTx(ctx, s.conversations, tx, origin, observation)
	if err != nil {
		return err
	}
	if observation.Outcome != seam.OutcomeFailed && observation.Outcome != seam.OutcomeCancelled {
		if observation.Source.Kind == "native_local_abandon" {
			if err = s.qualifyNativeRetry(ctx, tx, cmd, string(origin), observation, invocation); err != nil {
				return err
			}
		} else if err = s.qualifyOrdinaryRetry(ctx, tx, cmd, string(origin), observation, invocation); err != nil {
			return err
		}
	} else {
		if unknownRetryFields(cmd) {
			return invalid("unknown_retry_fields", "Unknown-outcome retry fields require the retained uncertain local-abandon source.")
		}
		if err = retryInvocationSettledTx(ctx, tx, observation, invocation); err != nil {
			return err
		}
	}
	// Transient admission refusals remain owned by the enrolled executor.
	if observation.Source.Kind == "admission_decision" && observation.Error != nil {
		switch observation.Error.Code {
		case seam.CodeGenerationStale, seam.CodeConfigStale, seam.CodeConversationBusy:
			return held("retry_rebasable", "This admission is still being reconciled. Wait for its outcome or cancel the attempt first.")
		}
	}
	var descendants int
	if err = tx.QueryRow(ctx, "WITH RECURSIVE descendants(task_id) AS (SELECT child_task_id FROM dag_edges WHERE run_id=? AND parent_task_id=? UNION SELECT e.child_task_id FROM dag_edges e JOIN descendants d ON e.parent_task_id=d.task_id WHERE e.run_id=?) SELECT COUNT(*) FROM descendants d JOIN dag_attempts a ON a.task_id=d.task_id", string(cmd.RunID), string(cmd.TaskID), string(cmd.RunID)).Scan(&descendants); err != nil {
		return err
	}
	if descendants > 0 {
		return held("retry_descendant", "A descendant attempt already accepted this predecessor")
	}
	return nil
}
