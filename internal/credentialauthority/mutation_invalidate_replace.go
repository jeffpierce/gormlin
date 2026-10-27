package credentialauthority

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// InvalidateTx and ReplaceSourceTx apply their mutation at once. The
// transaction argument is retired (always nil from callers).
func (a *Authority) InvalidateTx(ctx context.Context, _ *ledger.WriteTx, request InvalidateRequest) (Receipt, error) {
	if err := a.validateMutationTx(nil); err != nil {
		return Receipt{}, err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	return a.invalidate(ctx, request)
}

func (a *Authority) invalidate(ctx context.Context, request InvalidateRequest) (Receipt, error) {
	if request.CommandID == "" {
		return Receipt{}, validationFailure("command_id_missing")
	}
	if err := validateCommandID(request.CommandID); err != nil {
		return Receipt{}, err
	}
	if err := validateInvalidateRequest(request); err != nil {
		return Receipt{}, err
	}
	if err := a.validateConfig(ctx, ConfigValidationRequest{Action: "invalidate", ConfigRevision: request.ConfigRevision, ReferenceID: request.ReferenceID}); err != nil {
		return Receipt{}, err
	}
	ref, err := readReference(ctx, a.state, request.ReferenceID)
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
	nextResolver, err := incrementRevision(ref.ResolverRevision)
	if err != nil {
		return Receipt{}, err
	}
	now := a.clock()
	err = a.state.mutate(true, func(d *durable, _ map[string]map[int64]generationRow) error {
		r := d.refs[request.ReferenceID]
		r.Enabled, r.Revision, r.Generation, r.ResolverRevision, r.State = false, nextReferenceRevision, nil, nextResolver, "invalidated"
		d.refs[request.ReferenceID] = r
		return nil
	})
	if err != nil {
		return Receipt{}, err
	}
	a.log.Info("credential reference invalidated", "credential_reference_id", ref.ReferenceID, "account_id", ref.AccountID, "reason", request.Reason, "reference_revision", nextReferenceRevision)
	receipt := a.receipt("invalidate", request.CommandID, request.ConfigRevision, now)
	receipt.ReferenceID, receipt.AccountID, receipt.ReferenceRevision, receipt.Outcome = ref.ReferenceID, ref.AccountID, nextReferenceRevision, "invalidated"
	return receipt, nil
}

func (a *Authority) ReplaceSourceTx(ctx context.Context, _ *ledger.WriteTx, request ReplaceSourceRequest) (Receipt, error) {
	if err := a.validateMutationTx(nil); err != nil {
		return Receipt{}, err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	return a.replaceSource(ctx, request)
}

func (a *Authority) replaceSource(ctx context.Context, request ReplaceSourceRequest) (Receipt, error) {
	if request.CommandID == "" {
		return Receipt{}, validationFailure("command_id_missing")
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
	if err := a.validateConfig(ctx, ConfigValidationRequest{Action: "replace_source", ConfigRevision: request.ConfigRevision, AccountID: request.AccountID, SourceID: request.SourceID}); err != nil {
		return Receipt{}, err
	}
	source, err := readSource(ctx, a.state, request.SourceID)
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
	now := a.clock()
	if _, err := marshalLocator(request.Locator); err != nil {
		return Receipt{}, err
	}
	err = a.state.mutate(true, func(d *durable, _ map[string]map[int64]generationRow) error {
		s := d.sources[request.SourceID]
		s.Kind, s.Ownership, s.Locator, s.Revision = request.Kind, request.Ownership, request.Locator, nextSourceRevision
		d.sources[request.SourceID] = s
		for id, r := range d.refs {
			if r.SourceID != request.SourceID {
				continue
			}
			next, incErr := incrementRevision(r.ResolverRevision)
			if incErr != nil {
				return storageFailure("resolver_revision_overflow")
			}
			r.Generation, r.ResolverRevision, r.State = nil, next, "source_replaced"
			d.refs[id] = r
		}
		return nil
	})
	if err != nil {
		return Receipt{}, err
	}
	a.log.Info("credential source replaced", "source_id", request.SourceID, "account_id", source.AccountID, "kind", request.Kind, "source_revision", nextSourceRevision)
	receipt := a.receipt("replace_source", request.CommandID, request.ConfigRevision, now)
	receipt.SourceID, receipt.AccountID, receipt.SourceRevision, receipt.Outcome = request.SourceID, source.AccountID, nextSourceRevision, "replaced"
	return receipt, nil
}
