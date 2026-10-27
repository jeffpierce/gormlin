package conversation

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// guardOriginalDispatchTx prevents a late original-host write from creating
// competing terminal evidence after recovery already resolved the attempt.
// An operation with no in-process intent is admissible.
func guardOriginalDispatchTx(_ context.Context, _ *ledger.WriteTx, operationID string) error {
	in, ok := dispatchIntentFor(operationID)
	if !ok {
		return nil
	}
	if in.State == "recovered_completed" || in.State == "abandoned_terminal" || in.State == "abandoned_unknown" {
		return journalError(seam.CodeConversationActionConflict, "dispatch_already_reconciled", "The original dispatch was already reconciled; a late original-host write cannot create competing terminal evidence.")
	}
	return nil
}

// GuardDispatchEffectTx is injected into the usage owner to fence new provider
// attempts/effects without a package cycle.
func GuardDispatchEffectTx(ctx context.Context, tx *ledger.WriteTx, operationID seam.OpaqueID) error {
	return guardOriginalDispatchTx(ctx, tx, string(operationID))
}

func validateDispatchCommitTx(ctx context.Context, tx *ledger.WriteTx, req CommitRequest) error {
	if err := guardOriginalDispatchTx(ctx, tx, req.OperationID); err != nil {
		return err
	}
	journal.mu.Lock()
	for _, other := range journal.intents {
		if other.CommandID == req.CommandID && other.OperationID != req.OperationID {
			journal.mu.Unlock()
			return journalError(seam.CodeConversationActionConflict, "commit_command_reused", "This commit command identity belongs to another accepted operation.")
		}
	}
	journal.mu.Unlock()
	for _, active := range activeIntentsFor(req.ConversationID) {
		if active.OperationID != req.OperationID && active.OperationID != req.RecoverySourceOperationID {
			return journalError(seam.CodeConversationBusy, "commit_owned_by_sibling", "Another accepted operation owns this conversation.")
		}
	}
	in, ok := dispatchIntentFor(req.OperationID)
	if !ok {
		return nil
	}
	var original seam.SendCommand
	if err := json.Unmarshal([]byte(in.CommandJSON), &original); err != nil {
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
