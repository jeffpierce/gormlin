package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// guardOriginalDispatch prevents a late original-host write from creating
// competing terminal evidence after recovery already resolved the attempt.
// An operation with no in-process intent is admissible.
func guardOriginalDispatch(_ context.Context, operationID string) error {
	in, ok := dispatchIntentFor(operationID)
	if !ok {
		return nil
	}
	if in.State == "recovered_completed" || in.State == "abandoned_terminal" || in.State == "abandoned_unobserved" {
		return journalError(seam.CodeConversationActionConflict, "dispatch_already_reconciled", "The original dispatch was already reconciled; a late original-host write cannot create competing terminal evidence.")
	}
	return nil
}

// GuardDispatchEffect is injected into the usage owner to fence new provider
// attempts/effects without a package cycle.
func GuardDispatchEffect(ctx context.Context, operationID seam.OpaqueID) error {
	return guardOriginalDispatch(ctx, string(operationID))
}

func validateDispatchCommit(ctx context.Context, req CommitRequest) error {
	if err := guardOriginalDispatch(ctx, req.OperationID); err != nil {
		return err
	}
	for _, active := range activeIntentsFor(req.ConversationID) {
		if active.OperationID != req.OperationID && active.OperationID != req.RecoverySourceOperationID {
			return journalError(seam.CodeConversationBusy, "commit_owned_by_sibling", "Another accepted operation owns this conversation.")
		}
	}
	return nil
}
