package dag

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func nativeRetryFields(cmd seam.DAGTaskCommand) bool {
	return cmd.AcknowledgeUnknownOutcome || cmd.NativeAbandonReceiptID != "" || cmd.ExpectedSourceOperationID != ""
}

func validateNativeRetryShape(cmd seam.DAGTaskCommand) error {
	if cmd.OrphanReleaseReceiptID != "" {
		return nil
	}
	for _, id := range []seam.OpaqueID{cmd.NativeAbandonReceiptID, cmd.ExpectedSourceOperationID} {
		if id != "" && !validHoldID(id) {
			return invalid("native_retry_identity", "The native abandonment retry identity is invalid.")
		}
	}
	if !nativeRetryFields(cmd) {
		return nil
	}
	if cmd.Action != "retry" {
		return invalid("native_retry_action", "Native abandonment retry fields are only valid for retry.")
	}
	if !cmd.AcknowledgeUnknownOutcome || cmd.NativeAbandonReceiptID == "" || cmd.ExpectedSourceOperationID == "" {
		return invalid("native_retry_shape", "Native abandonment retry requires explicit acknowledgement and both exact source identities.")
	}
	return nil
}

func (s *Store) qualifyNativeRetry(ctx context.Context, tx *ledger.WriteTx, cmd seam.DAGTaskCommand, origin string, observation seam.ChildResultObservation, selected *conversation.QualifiedWorkInvocation) error {
	if observation.Source.Kind != "native_local_abandon" || observation.Outcome != seam.OutcomeUncertain {
		return held("retry_source", "Native abandonment retry requires the retained uncertain native source.")
	}
	if observation.ChildWorkOriginID != seam.OpaqueID(origin) || observation.Source.ReceiptID != cmd.NativeAbandonReceiptID || observation.Source.OperationID != cmd.ExpectedSourceOperationID {
		return conflict("native_retry_source", "The native abandonment receipt does not match the selected DAG attempt.")
	}
	if err := nativeAbandonRetrySettledTx(ctx, tx, selected); err != nil {
		return err
	}
	var retained int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM dag_results WHERE attempt_id=? AND result_id=? AND receipt_id=? AND outcome='uncertain' AND json_extract(source_json,'$.kind')='native_local_abandon' AND json_extract(source_json,'$.operation_id')=? AND json_extract(source_json,'$.receipt_id')=?`, cmd.ExpectedAttemptID, observation.ResultID, observation.ReceiptID, cmd.ExpectedSourceOperationID, cmd.NativeAbandonReceiptID).Scan(&retained); err != nil {
		return err
	}
	if retained != 1 {
		return held("native_retry_not_reconciled", "The unknown native result is still being retained in Jobs. Refresh before retrying.")
	}
	var duplicate string
	err := tx.QueryRow(ctx, `SELECT command_id FROM dag_commands WHERE json_extract(mutation_json,'$.native_abandon_retry.abandon_receipt_id')=? LIMIT 1`, string(cmd.NativeAbandonReceiptID)).Scan(&duplicate)
	if err == nil {
		return conflict("native_retry_used", "This native abandonment receipt already has an explicit retry child.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func nativeRetryReceipt(cmd seam.DAGTaskCommand) *seam.DAGNativeAbandonRetryReceipt {
	if cmd.OrphanReleaseReceiptID != "" || !nativeRetryFields(cmd) {
		return nil
	}
	return &seam.DAGNativeAbandonRetryReceipt{
		Recovery:        cmd.Recovery,
		SourceAttemptID: cmd.ExpectedAttemptID, SourceOperationID: cmd.ExpectedSourceOperationID,
		AbandonReceiptID: cmd.NativeAbandonReceiptID, AcknowledgeUnknownOutcome: true,
	}
}

func (s *Store) readNativeRetryForAttempt(ctx context.Context, q queryer, taskID, attemptID seam.OpaqueID) (*seam.DAGNativeAbandonRetryReceipt, error) {
	var newRun, savedTask, principal string
	if err := q.QueryRow(ctx, "SELECT a.run_id,a.task_id,r.principal_id FROM dag_attempts a JOIN dag_runs r ON r.run_id=a.run_id WHERE a.attempt_id=?", string(attemptID)).Scan(&newRun, &savedTask, &principal); err != nil {
		return nil, err
	}
	if savedTask != string(taskID) {
		return nil, invalid("native_retry_projection", "The retry mutation is outside the requested DAG task.")
	}
	rows, err := q.Query(ctx, "SELECT command_id,principal_id,mutation_json FROM dag_commands WHERE json_extract(mutation_json,'$.native_abandon_retry') IS NOT NULL AND json_extract(mutation_json,'$.attempt_id')=?", string(attemptID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found *seam.DAGNativeAbandonRetryReceipt
	for rows.Next() {
		var savedCommand, savedPrincipal, raw string
		if err = rows.Scan(&savedCommand, &savedPrincipal, &raw); err != nil {
			return nil, err
		}
		var mutation seam.DAGMutation
		if len(raw) > seam.MaxWorkCommandBytes || json.Unmarshal([]byte(raw), &mutation) != nil || mutation.SchemaVersion != seam.DAGMutationSchema || mutation.Disposition != "retried" || mutation.CommandID != seam.OpaqueID(savedCommand) || mutation.ReceiptID == "" || savedPrincipal != principal || mutation.RunID != seam.OpaqueID(newRun) || mutation.TaskID != taskID || mutation.AttemptID != attemptID || mutation.NativeAbandonRetry == nil || mutation.OrdinaryOrphanRetry != nil {
			return nil, invalid("native_retry_projection", "The saved native abandonment retry mutation is invalid.")
		}
		link := mutation.NativeAbandonRetry
		if link.SourceAttemptID == "" || link.SourceAttemptID == attemptID || link.SourceOperationID == "" || link.AbandonReceiptID == "" || !link.AcknowledgeUnknownOutcome {
			return nil, invalid("native_retry_projection", "The saved native abandonment retry link is incomplete.")
		}
		if link.Recovery != nil && !validRecoveryReceipt(*link.Recovery, seam.OpaqueID(savedCommand), seam.OpaqueID(newRun), taskID, link) {
			return nil, invalid("native_retry_projection", "The saved recovery actor provenance is inconsistent.")
		}
		if found != nil {
			return nil, invalid("native_retry_projection", "The new DAG attempt has multiple native abandonment retry links.")
		}
		found = link
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if found == nil {
		return nil, nil
	}
	var oldRun, oldTask string
	if err = q.QueryRow(ctx, "SELECT run_id,task_id FROM dag_attempts WHERE attempt_id=?", string(found.SourceAttemptID)).Scan(&oldRun, &oldTask); err != nil {
		return nil, invalid("native_retry_projection", "The retry source attempt is missing.")
	}
	if oldRun != newRun || oldTask != string(taskID) {
		return nil, invalid("native_retry_projection", "The retry source attempt is outside the same DAG task and run.")
	}
	var sourceJSON, outcome string
	err = q.QueryRow(ctx, "SELECT source_json,outcome FROM dag_results WHERE attempt_id=? AND json_extract(source_json,'$.kind')='native_local_abandon' AND json_extract(source_json,'$.operation_id')=? AND json_extract(source_json,'$.receipt_id')=?", string(found.SourceAttemptID), string(found.SourceOperationID), string(found.AbandonReceiptID)).Scan(&sourceJSON, &outcome)
	if errors.Is(err, sql.ErrNoRows) || outcome != string(seam.OutcomeUncertain) {
		return nil, invalid("native_retry_projection", "The retry link does not point to the retained uncertain native result.")
	}
	if err != nil {
		return nil, err
	}
	var source seam.ChildResultSource
	if json.Unmarshal([]byte(sourceJSON), &source) != nil || source.Kind != "native_local_abandon" || source.OperationID != found.SourceOperationID || source.ReceiptID != found.AbandonReceiptID || source.DecisionCommandID != "" || source.RecoveryEventID != "" {
		return nil, invalid("native_retry_projection", "The retry link source receipt is inconsistent.")
	}
	return found, nil
}

func validRecoveryReceipt(inv seam.WorkerRecoveryInvocation, commandID, runID seam.OpaqueID, taskID seam.OpaqueID, link *seam.DAGNativeAbandonRetryReceipt) bool {
	if inv.Call.Name != "worker_recovery" || inv.Call.ID == "" || inv.Actor.ToolCallID == "" || string(inv.Call.ID) != inv.Actor.ToolCallID || seam.WorkerRecoveryCommandID(inv) != commandID {
		return false
	}
	req, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	return err == nil && req.Action == "retry_native" && req.OperationID == link.SourceOperationID && req.RunID == runID && req.TaskID == taskID && req.ExpectedAttemptID == link.SourceAttemptID && req.NativeAbandonReceiptID == link.AbandonReceiptID && req.AcknowledgeUnknownOutcome != nil && *req.AcknowledgeUnknownOutcome
}
