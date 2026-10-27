package credentialauthority

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// EnrollSourceTx enrolls a source. The transaction argument is retired (always
// nil from callers); the change is applied and written to settings.json at once.
func (a *Authority) EnrollSourceTx(ctx context.Context, _ *ledger.WriteTx, request EnrollSourceRequest) (Receipt, error) {
	if err := a.validateMutationTx(nil); err != nil {
		return Receipt{}, err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	return a.enrollSource(ctx, request)
}

func (a *Authority) enrollSource(ctx context.Context, request EnrollSourceRequest) (Receipt, error) {
	if request.CommandID == "" {
		return Receipt{}, validationFailure("command_id_missing")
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
	if err := a.validateConfig(ctx, ConfigValidationRequest{Action: "enroll_source", ConfigRevision: request.ConfigRevision, AccountID: request.AccountID, SourceID: request.SourceID}); err != nil {
		return Receipt{}, err
	}
	if exists, _ := sourceExists(ctx, a.state, request.SourceID); exists {
		return Receipt{}, conflictFailure("source_exists")
	}
	now := a.clock()
	if _, err := marshalLocator(request.Locator); err != nil {
		return Receipt{}, err
	}
	// One sign-in, one account: enrolling the same source kind at the same
	// locator again minted "Claude subscription 2" over one Claude login
	// (2026-10-15, found 2026-10-22). Refuse and name the owning account.
	if owner, found := a.state.enabledSourceAt(request.Kind, request.Locator); found {
		a.log.Warn("source enrollment refused: locator already enrolled", "source_id", request.SourceID, "kind", request.Kind, "owning_account_id", owner)
		return Receipt{}, duplicateSourceFailure(owner)
	}
	err := a.state.mutate(true, func(d *durable, _ map[string]map[int64]generationRow) error {
		d.sources[request.SourceID] = SourceRecord{SourceID: request.SourceID, AccountID: request.AccountID, Kind: request.Kind, Ownership: request.Ownership, Locator: request.Locator, Revision: 1, Enabled: true}
		return nil
	})
	if err != nil {
		return Receipt{}, err
	}
	receipt := a.receipt("enroll_source", request.CommandID, request.ConfigRevision, now)
	receipt.SourceID, receipt.AccountID, receipt.SourceRevision, receipt.Outcome = request.SourceID, request.AccountID, 1, "enrolled"
	return receipt, nil
}
