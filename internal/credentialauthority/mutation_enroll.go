package credentialauthority

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// EnrollSourceTx applies enrollment to tx. Its receipt is provisional until the caller commits tx; on error the caller must roll back the whole transaction.
func (a *Authority) EnrollSourceTx(ctx context.Context, tx *ledger.WriteTx, request EnrollSourceRequest) (Receipt, error) {
	if err := a.validateMutationTx(tx); err != nil {
		return Receipt{}, err
	}
	if request.CommandID == "" {
		return Receipt{}, validationFailure("command_id_missing")
	}
	digest := func() (string, error) { return digestRequest("enroll_source", request) }
	if receipt, replay, replayErr := replayAction(ctx, tx, request.CommandID, digest); replay || replayErr != nil {
		return receipt, replayErr
	}
	if err := validateCommandID(request.CommandID); err != nil {
		return Receipt{}, err
	}
	if err := validateSourceRequest(request); err != nil {
		return Receipt{}, err
	}
	if request.Ownership != OwnershipVendorObserver {
		return Receipt{}, holdError("HOLD-CREDENTIAL-CHILD-MUTATION-FENCE-001", "qualify an explicit source ownership and mutation fence before enrollment", "delegated or managed source writers are held in L2")
	}
	if err := a.validateConfig(ctx, tx, ConfigValidationRequest{Action: "enroll_source", ConfigRevision: request.ConfigRevision, AccountID: request.AccountID, SourceID: request.SourceID}); err != nil {
		return Receipt{}, err
	}
	if exists, err := sourceExists(ctx, tx, request.SourceID); err != nil {
		return Receipt{}, storageFailure("source_lookup")
	} else if exists {
		return Receipt{}, conflictFailure("source_exists")
	}
	now := a.clock()
	locator, err := marshalLocator(request.Locator)
	if err != nil {
		return Receipt{}, err
	}
	// One sign-in, one account: enrolling the same source kind at the same
	// locator again minted "Claude subscription 2" over one Claude login
	// (2026-10-15, found 2026-10-22). Refuse and name the owning account.
	var owner string
	switch err := tx.QueryRow(ctx, `SELECT account_id FROM credential_sources WHERE kind=? AND locator_json=? AND enabled=1 LIMIT 1`, request.Kind, locator).Scan(&owner); {
	case err == nil:
		return Receipt{}, duplicateSourceFailure(owner)
	case !errors.Is(err, sql.ErrNoRows):
		return Receipt{}, storageFailure("source_duplicate_lookup")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO credential_sources(source_id,account_id,kind,ownership,locator_json,revision,enabled,created_at,updated_at) VALUES(?,?,?,?,?,1,1,?,?)`, request.SourceID, request.AccountID, request.Kind, request.Ownership, locator, now.UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano)); err != nil {
		return Receipt{}, storageFailure("source_insert")
	}
	receipt := a.receipt("enroll_source", request.CommandID, request.ConfigRevision, now)
	receipt.SourceID, receipt.AccountID, receipt.SourceRevision, receipt.Outcome = request.SourceID, request.AccountID, 1, "enrolled"
	if err := insertAction(ctx, tx, request.CommandID, digest, receipt, request.ConfigRevision, 0, now); err != nil {
		return Receipt{}, err
	}
	return receipt, nil
}
