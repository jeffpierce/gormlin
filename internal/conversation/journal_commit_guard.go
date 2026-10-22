package conversation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// guardOriginalDispatchTx prevents a late original-host write from creating
// competing terminal evidence after recovery already resolved the attempt.
// Missing intents are legacy rows and remain admissible to preserve their
// existing receipt/frame coverage.
func guardOriginalDispatchTx(ctx context.Context, tx *ledger.WriteTx, operationID string) error {
	var state string
	err := tx.QueryRow(ctx, `SELECT state FROM dispatch_intents WHERE operation_id=?`, operationID).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if state == "recovered_completed" || state == "abandoned_terminal" || state == "abandoned_unknown" {
		return journalError(seam.CodeConversationActionConflict, "dispatch_already_reconciled", "The original dispatch was already reconciled; a late original-host write cannot create competing terminal evidence.")
	}
	return nil
}

// GuardDispatchEffectTx is injected into the usage owner to fence new provider
// attempts/effects in its existing writer transaction without a package cycle.
func GuardDispatchEffectTx(ctx context.Context, tx *ledger.WriteTx, operationID seam.OpaqueID) error {
	return guardOriginalDispatchTx(ctx, tx, string(operationID))
}

func validateDispatchCommitTx(ctx context.Context, tx *ledger.WriteTx, req CommitRequest) error {
	if err := guardOriginalDispatchTx(ctx, tx, req.OperationID); err != nil {
		return err
	}
	var conflicting int
	if err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM conversation_actions WHERE command_id=?) +
		(SELECT count(*) FROM dispatch_intents WHERE command_id=? AND operation_id<>?)`, req.CommandID, req.CommandID, req.OperationID).Scan(&conflicting); err != nil {
		return err
	}
	if conflicting != 0 {
		return journalError(seam.CodeConversationActionConflict, "commit_command_reused", "This commit command identity belongs to another action or accepted operation.")
	}
	var owner string
	err := tx.QueryRow(ctx, `SELECT operation_id FROM dispatch_intents WHERE conversation_id=? AND active=1`, req.ConversationID).Scan(&owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if owner != "" && owner != req.OperationID && owner != req.RecoverySourceOperationID {
		return journalError(seam.CodeConversationBusy, "commit_owned_by_sibling", "Another accepted operation owns this conversation.")
	}
	var raw string
	err = tx.QueryRow(ctx, `SELECT command_json FROM dispatch_intents WHERE operation_id=?`, req.OperationID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var original seam.SendCommand
	if err := json.Unmarshal([]byte(raw), &original); err != nil {
		return err
	}
	input, err := json.Marshal(original.Input)
	if err != nil {
		return err
	}
	if original.ConversationID != seam.OpaqueID(req.ConversationID) || original.CommandID != seam.OpaqueID(req.CommandID) ||
		original.ExpectedConversationGeneration != int(req.ExpectedGeneration) || !bytes.Equal(input, req.UserMessage.Content) {
		return journalError(seam.CodeConversationActionConflict, "accepted_input_changed", "Commit does not match the immutable accepted input and coordinates.")
	}
	return nil
}
