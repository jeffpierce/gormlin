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

func ordinaryRetryFields(cmd seam.DAGTaskCommand) bool {
	return cmd.OrphanReleaseReceiptID != ""
}

func unknownRetryFields(cmd seam.DAGTaskCommand) bool {
	return cmd.AcknowledgeUnknownOutcome || cmd.NativeAbandonReceiptID != "" || cmd.OrphanReleaseReceiptID != "" || cmd.ExpectedSourceOperationID != ""
}

func validateOrdinaryRetryShape(cmd seam.DAGTaskCommand) error {
	if cmd.OrphanReleaseReceiptID != "" && !validHoldID(cmd.OrphanReleaseReceiptID) {
		return invalid("ordinary_retry_identity", "The ordinary owner-release receipt identity is invalid.")
	}
	if !ordinaryRetryFields(cmd) {
		return nil
	}
	if cmd.NativeAbandonReceiptID != "" || cmd.Recovery != nil || cmd.Action != "retry" || !cmd.AcknowledgeUnknownOutcome || cmd.ExpectedSourceOperationID == "" {
		return invalid("ordinary_retry_shape", "Ordinary owner-loss retry requires retry action, exact source operation and explicit acknowledgement without native recovery fields.")
	}
	if !validHoldID(cmd.ExpectedSourceOperationID) {
		return invalid("ordinary_retry_identity", "The ordinary source operation identity is invalid.")
	}
	return nil
}

func (s *Store) qualifyOrdinaryRetry(ctx context.Context, tx *ledger.WriteTx, cmd seam.DAGTaskCommand, origin string, observation seam.ChildResultObservation, selected *conversation.QualifiedWorkInvocation) error {
	if observation.Source.Kind != "ordinary_local_abandon" || observation.Outcome != seam.OutcomeUncertain {
		return held("retry_source", "Ordinary owner-loss retry requires the retained uncertain ordinary source.")
	}
	if observation.ChildWorkOriginID != seam.OpaqueID(origin) || observation.Source.ReceiptID != cmd.OrphanReleaseReceiptID || observation.Source.OperationID != cmd.ExpectedSourceOperationID {
		return conflict("ordinary_retry_source", "The ordinary owner-release receipt does not match the selected DAG attempt.")
	}
	if err := ordinaryRetrySettledTx(ctx, tx, selected); err != nil {
		return err
	}
	var retained int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM dag_results WHERE attempt_id=? AND result_id=? AND receipt_id=? AND outcome='uncertain' AND json_extract(source_json,'$.kind')='ordinary_local_abandon' AND json_extract(source_json,'$.operation_id')=? AND json_extract(source_json,'$.receipt_id')=?`, cmd.ExpectedAttemptID, observation.ResultID, observation.ReceiptID, cmd.ExpectedSourceOperationID, cmd.OrphanReleaseReceiptID).Scan(&retained); err != nil {
		return err
	}
	if retained != 1 {
		return held("ordinary_retry_not_reconciled", "The unknown ordinary owner-loss result is still being retained in Jobs. Refresh before retrying.")
	}
	var duplicate string
	err := tx.QueryRow(ctx, `SELECT command_id FROM dag_commands WHERE json_extract(mutation_json,'$.ordinary_orphan_retry.orphan_release_receipt_id')=? LIMIT 1`, string(cmd.OrphanReleaseReceiptID)).Scan(&duplicate)
	if err == nil {
		return conflict("ordinary_retry_used", "This ordinary owner-release receipt already has an explicit retry child.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func ordinaryRetryReceipt(cmd seam.DAGTaskCommand) *seam.DAGOrdinaryOrphanRetryReceipt {
	if !ordinaryRetryFields(cmd) {
		return nil
	}
	return &seam.DAGOrdinaryOrphanRetryReceipt{SourceAttemptID: cmd.ExpectedAttemptID, SourceOperationID: cmd.ExpectedSourceOperationID, OrphanReleaseReceiptID: cmd.OrphanReleaseReceiptID, AcknowledgeUnknownOutcome: true}
}

func ordinaryRetrySettledTx(ctx context.Context, tx *ledger.WriteTx, selected *conversation.QualifiedWorkInvocation) error {
	if selected == nil {
		return held("ordinary_retry_missing", "The abandoned ordinary dispatch is unavailable.")
	}
	i := selected.Invocation
	operation, conversationID := i.Accepted.OperationID, i.Accepted.ConversationID
	if i.Active || i.State != "abandoned_unknown" {
		return held("ordinary_retry_active", "The selected ordinary dispatch is not durably abandoned with unknown outcome.")
	}
	var competing int
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM dispatch_intents WHERE conversation_id=? AND active=1 AND operation_id<>?", conversationID, operation).Scan(&competing); err != nil {
		return err
	}
	if competing != 0 {
		return held("ordinary_retry_competing_dispatch", "The selected child conversation has another active dispatch; retry remains held until that dispatch settles.")
	}
	var receipts int
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM receipts WHERE operation_id=?", operation).Scan(&receipts); err != nil {
		return err
	}
	if receipts != 0 {
		return held("ordinary_retry_terminal_receipt", "The abandoned ordinary operation has a provider receipt and must be reconciled first.")
	}
	return nil
}

func (s *Store) readOrdinaryRetryForAttempt(ctx context.Context, q queryer, taskID, attemptID seam.OpaqueID) (*seam.DAGOrdinaryOrphanRetryReceipt, error) {
	var newRun, savedTask, principal string
	if err := q.QueryRow(ctx, "SELECT a.run_id,a.task_id,r.principal_id FROM dag_attempts a JOIN dag_runs r ON r.run_id=a.run_id WHERE a.attempt_id=?", string(attemptID)).Scan(&newRun, &savedTask, &principal); err != nil {
		return nil, err
	}
	if savedTask != string(taskID) {
		return nil, invalid("ordinary_retry_projection", "The ordinary retry mutation is outside the requested DAG task.")
	}
	rows, err := q.Query(ctx, "SELECT command_id,principal_id,mutation_json FROM dag_commands WHERE json_extract(mutation_json,'$.ordinary_orphan_retry') IS NOT NULL AND json_extract(mutation_json,'$.attempt_id')=?", string(attemptID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var found *seam.DAGOrdinaryOrphanRetryReceipt
	for rows.Next() {
		var savedCommand, savedPrincipal, raw string
		if err = rows.Scan(&savedCommand, &savedPrincipal, &raw); err != nil {
			return nil, err
		}
		var mutation seam.DAGMutation
		if len(raw) > seam.MaxWorkCommandBytes || json.Unmarshal([]byte(raw), &mutation) != nil || mutation.SchemaVersion != seam.DAGMutationSchema || mutation.Disposition != "retried" || mutation.CommandID != seam.OpaqueID(savedCommand) || mutation.ReceiptID == "" || savedPrincipal != principal || mutation.RunID != seam.OpaqueID(newRun) || mutation.TaskID != taskID || mutation.AttemptID != attemptID || mutation.OrdinaryOrphanRetry == nil || mutation.NativeAbandonRetry != nil {
			return nil, invalid("ordinary_retry_projection", "The saved ordinary retry mutation is invalid.")
		}
		link := mutation.OrdinaryOrphanRetry
		if link.SourceAttemptID == "" || link.SourceAttemptID == attemptID || link.SourceOperationID == "" || link.OrphanReleaseReceiptID == "" || !link.AcknowledgeUnknownOutcome || found != nil {
			return nil, invalid("ordinary_retry_projection", "The saved ordinary retry link is incomplete or duplicated.")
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
		return nil, invalid("ordinary_retry_projection", "The retry source attempt is missing.")
	}
	if oldRun != newRun || oldTask != string(taskID) {
		return nil, invalid("ordinary_retry_projection", "The retry source attempt is outside the same DAG task and run.")
	}
	var sourceJSON, outcome string
	err = q.QueryRow(ctx, "SELECT source_json,outcome FROM dag_results WHERE attempt_id=? AND json_extract(source_json,'$.kind')='ordinary_local_abandon' AND json_extract(source_json,'$.operation_id')=? AND json_extract(source_json,'$.receipt_id')=?", string(found.SourceAttemptID), string(found.SourceOperationID), string(found.OrphanReleaseReceiptID)).Scan(&sourceJSON, &outcome)
	if errors.Is(err, sql.ErrNoRows) || outcome != string(seam.OutcomeUncertain) {
		return nil, invalid("ordinary_retry_projection", "The retry link does not point to the retained uncertain ordinary result.")
	}
	if err != nil {
		return nil, err
	}
	var source seam.ChildResultSource
	if json.Unmarshal([]byte(sourceJSON), &source) != nil || source.Kind != "ordinary_local_abandon" || source.OperationID != found.SourceOperationID || source.ReceiptID != found.OrphanReleaseReceiptID || source.DecisionCommandID != "" || source.RecoveryEventID != "" {
		return nil, invalid("ordinary_retry_projection", "The retry link source receipt is inconsistent.")
	}
	return found, nil
}
