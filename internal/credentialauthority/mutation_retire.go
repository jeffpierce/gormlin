package credentialauthority

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RetireSourceRequest retires one source that the saved provider graph no
// longer references (its account was removed). ConfigRevision is the revision
// that dropped the reference; the configuration guard refuses the retirement
// while any reference at that revision still reads the source.
type RetireSourceRequest struct {
	CommandID      string
	ConfigRevision seam.ConfigRevision
	SourceID       string
	AccountID      string
	Reason         string // closed cause, e.g. "account_removed"
}

// RetireSource durably switches off a removed account's source and every
// reference that read it, so no later scan, resolution or duplicate check can
// treat the source as held. Rows are kept, not deleted: generations and past
// receipts still name them. Retiring an already retired source is a no-op
// receipt with outcome "already_retired".
func (a *Authority) RetireSource(ctx context.Context, request RetireSourceRequest) (Receipt, error) {
	tx, err := a.beginWrite(ctx)
	if err != nil {
		return Receipt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	receipt, err := a.RetireSourceTx(ctx, tx, request)
	if err != nil {
		return Receipt{}, err
	}
	if err := tx.Commit(); err != nil {
		return Receipt{}, storageFailure("retire_source_commit")
	}
	a.logReceipt(receipt)
	return receipt, nil
}

// RetireSourceTx applies the retirement to tx. Its receipt is provisional until
// the caller commits tx; on error the caller must roll back the transaction.
func (a *Authority) RetireSourceTx(ctx context.Context, tx *ledger.WriteTx, request RetireSourceRequest) (Receipt, error) {
	if err := a.validateMutationTx(tx); err != nil {
		return Receipt{}, err
	}
	if request.CommandID == "" {
		return Receipt{}, validationFailure("command_id_missing")
	}
	digest := func() (string, error) { return digestRequest("retire_source", request) }
	if receipt, replay, replayErr := replayAction(ctx, tx, request.CommandID, digest); replay || replayErr != nil {
		return receipt, replayErr
	}
	if err := validateCommandID(request.CommandID); err != nil {
		return Receipt{}, err
	}
	if request.SourceID == "" || request.AccountID == "" || !bounded(request.SourceID, maxText) || !bounded(request.AccountID, maxText) || !bounded(request.Reason, maxText) {
		return Receipt{}, validationFailure("retire_source_identity")
	}
	if err := a.validateConfig(ctx, tx, ConfigValidationRequest{Action: "retire_source", ConfigRevision: request.ConfigRevision, AccountID: request.AccountID, SourceID: request.SourceID}); err != nil {
		return Receipt{}, err
	}
	source, err := readSource(ctx, tx, request.SourceID)
	if err != nil {
		return Receipt{}, storageFailure("source_lookup")
	}
	if source.AccountID != request.AccountID {
		return Receipt{}, conflictFailure("source_account_mismatch")
	}
	now := a.clock()
	receipt := a.receipt("retire_source", request.CommandID, request.ConfigRevision, now)
	receipt.SourceID, receipt.AccountID, receipt.SourceRevision, receipt.Outcome = source.SourceID, source.AccountID, source.Revision, "already_retired"
	if source.Enabled {
		next, err := incrementRevision(source.Revision)
		if err != nil {
			return Receipt{}, err
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		if _, err := tx.Exec(ctx, `UPDATE credential_sources SET enabled=0,revision=revision+1,updated_at=? WHERE source_id=? AND revision=?`, stamp, source.SourceID, source.Revision); err != nil {
			return Receipt{}, storageFailure("source_retire")
		}
		if _, err := tx.Exec(ctx, `UPDATE credential_references SET enabled=0,revision=revision+1,current_generation=NULL,resolver_revision=resolver_revision+1,state='retired',updated_at=? WHERE source_id=? AND enabled=1`, stamp, source.SourceID); err != nil {
			return Receipt{}, storageFailure("reference_retire")
		}
		receipt.SourceRevision, receipt.Outcome = next, "retired"
	}
	if err := insertAction(ctx, tx, request.CommandID, digest, receipt, request.ConfigRevision, source.Revision, now); err != nil {
		return Receipt{}, err
	}
	return receipt, nil
}
