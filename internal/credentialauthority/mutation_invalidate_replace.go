package credentialauthority

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// InvalidateTx and ReplaceSourceTx apply mutations to tx. Their receipts are provisional until the caller commits tx; on error the caller must roll back the whole transaction.
func (a *Authority) InvalidateTx(ctx context.Context, tx *ledger.WriteTx, request InvalidateRequest) (Receipt, error) {
	if err := a.validateMutationTx(tx); err != nil {
		return Receipt{}, err
	}
	if request.CommandID == "" {
		return Receipt{}, validationFailure("command_id_missing")
	}
	digest := func() (string, error) { return digestRequest("invalidate", request) }
	if receipt, replay, replayErr := replayAction(ctx, tx, request.CommandID, digest); replay || replayErr != nil {
		return receipt, replayErr
	}
	if err := validateCommandID(request.CommandID); err != nil {
		return Receipt{}, err
	}
	if err := validateInvalidateRequest(request); err != nil {
		return Receipt{}, err
	}
	if err := a.validateConfig(ctx, tx, ConfigValidationRequest{Action: "invalidate", ConfigRevision: request.ConfigRevision, ReferenceID: request.ReferenceID}); err != nil {
		return Receipt{}, err
	}
	ref, err := readReference(ctx, tx, request.ReferenceID)
	if err != nil {
		return Receipt{}, storageFailure("reference_lookup")
	}
	if ref.Revision != request.ExpectedReferenceRevision {
		return Receipt{}, conflictFailure("reference_revision")
	}
	nextReferenceRevision, err := incrementRevision(ref.Revision)
	if err != nil {
		return Receipt{}, err
	}
	if _, err := incrementRevision(ref.ResolverRevision); err != nil {
		return Receipt{}, err
	}
	now := a.clock()
	if _, err := tx.Exec(ctx, `UPDATE credential_references SET enabled=0,revision=revision+1,current_generation=NULL,resolver_revision=resolver_revision+1,state='invalidated',updated_at=? WHERE credential_reference_id=? AND revision=?`, now.UTC().Format(time.RFC3339Nano), request.ReferenceID, request.ExpectedReferenceRevision); err != nil {
		return Receipt{}, storageFailure("reference_invalidate")
	}
	receipt := a.receipt("invalidate", request.CommandID, request.ConfigRevision, now)
	receipt.ReferenceID, receipt.AccountID, receipt.ReferenceRevision, receipt.Outcome = ref.ReferenceID, ref.AccountID, nextReferenceRevision, "invalidated"
	if err := insertAction(ctx, tx, request.CommandID, digest, receipt, request.ConfigRevision, request.ExpectedReferenceRevision, now); err != nil {
		return Receipt{}, err
	}
	return receipt, nil
}

func (a *Authority) ReplaceSourceTx(ctx context.Context, tx *ledger.WriteTx, request ReplaceSourceRequest) (Receipt, error) {
	if err := a.validateMutationTx(tx); err != nil {
		return Receipt{}, err
	}
	if request.CommandID == "" {
		return Receipt{}, validationFailure("command_id_missing")
	}
	digest := func() (string, error) { return digestRequest("replace_source", request) }
	if receipt, replay, replayErr := replayAction(ctx, tx, request.CommandID, digest); replay || replayErr != nil {
		return receipt, replayErr
	}
	if err := validateCommandID(request.CommandID); err != nil {
		return Receipt{}, err
	}
	if err := validateReplaceSourceRequest(request); err != nil {
		return Receipt{}, err
	}
	if request.Ownership != OwnershipVendorObserver {
		return Receipt{}, holdError("HOLD-CREDENTIAL-CHILD-MUTATION-FENCE-001", "qualify an explicit source ownership and mutation fence before replacement", "delegated or managed source writers are held in L2")
	}
	if err := a.validateConfig(ctx, tx, ConfigValidationRequest{Action: "replace_source", ConfigRevision: request.ConfigRevision, AccountID: request.AccountID, SourceID: request.SourceID}); err != nil {
		return Receipt{}, err
	}
	source, err := readSource(ctx, tx, request.SourceID)
	if err != nil {
		return Receipt{}, storageFailure("source_lookup")
	}
	if request.AccountID != "" && source.AccountID != request.AccountID {
		return Receipt{}, conflictFailure("source_account_mismatch")
	}
	if source.Revision != request.ExpectedSourceRevision {
		return Receipt{}, conflictFailure("source_revision")
	}
	nextSourceRevision, err := incrementRevision(source.Revision)
	if err != nil {
		return Receipt{}, err
	}
	var overflowingResolvers int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM credential_references WHERE source_id=? AND resolver_revision=?`, request.SourceID, 9223372036854775807).Scan(&overflowingResolvers); err != nil {
		return Receipt{}, storageFailure("resolver_revision_lookup")
	}
	if overflowingResolvers != 0 {
		return Receipt{}, storageFailure("resolver_revision_overflow")
	}
	now := a.clock()
	locator, err := marshalLocator(request.Locator)
	if err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE credential_sources SET kind=?,ownership=?,locator_json=?,revision=revision+1,updated_at=? WHERE source_id=? AND revision=?`, request.Kind, request.Ownership, locator, now.UTC().Format(time.RFC3339Nano), request.SourceID, request.ExpectedSourceRevision); err != nil {
		return Receipt{}, storageFailure("source_update")
	}
	if _, err := tx.Exec(ctx, `UPDATE credential_references SET current_generation=NULL,resolver_revision=resolver_revision+1,state='source_replaced',updated_at=? WHERE source_id=?`, now.UTC().Format(time.RFC3339Nano), request.SourceID); err != nil {
		return Receipt{}, storageFailure("reference_source_fence")
	}
	receipt := a.receipt("replace_source", request.CommandID, request.ConfigRevision, now)
	receipt.SourceID, receipt.AccountID, receipt.SourceRevision, receipt.Outcome = request.SourceID, source.AccountID, nextSourceRevision, "replaced"
	if err := insertAction(ctx, tx, request.CommandID, digest, receipt, request.ConfigRevision, request.ExpectedSourceRevision, now); err != nil {
		return Receipt{}, err
	}
	return receipt, nil
}
