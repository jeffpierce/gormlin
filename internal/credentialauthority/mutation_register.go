package credentialauthority

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// RegisterReferenceTx registers a reference and its grants. The transaction
// argument is retired (always nil from callers).
func (a *Authority) RegisterReferenceTx(ctx context.Context, _ *ledger.WriteTx, request RegisterReferenceRequest) (Receipt, error) {
	if err := a.validateMutationTx(nil); err != nil {
		return Receipt{}, err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	return a.registerReference(ctx, request)
}

func (a *Authority) registerReference(ctx context.Context, request RegisterReferenceRequest) (Receipt, error) {
	if request.CommandID == "" {
		return Receipt{}, validationFailure("command_id_missing")
	}
	if err := validateCommandID(request.CommandID); err != nil {
		return Receipt{}, err
	}
	if err := validateReferenceRequest(request); err != nil {
		return Receipt{}, err
	}
	if err := a.validateConfig(ctx, ConfigValidationRequest{Action: "register_reference", ConfigRevision: request.ConfigRevision, AccountID: request.AccountID, ReferenceID: request.ReferenceID, SourceID: request.SourceID, Grants: request.Grants, Enabled: &request.Enabled}); err != nil {
		return Receipt{}, err
	}
	source, err := readSource(ctx, a.state, request.SourceID)
	if err != nil {
		return Receipt{}, storageFailure("source_lookup")
	}
	if source.AccountID != request.AccountID {
		return Receipt{}, conflictFailure("source_account_mismatch")
	}
	ref, refErr := readReference(ctx, a.state, request.ReferenceID)
	creating := refErr == errNotFound
	if refErr != nil && !creating {
		return Receipt{}, storageFailure("reference_lookup")
	}
	var newRevision, newResolver int64 = 1, 1
	if creating {
		if request.ExpectedReferenceRevision != 0 {
			return Receipt{}, conflictFailure("reference_create_revision")
		}
	} else {
		if request.ExpectedReferenceRevision <= 0 || ref.Revision != request.ExpectedReferenceRevision {
			return Receipt{}, conflictFailure("reference_revision")
		}
		if ref.AccountID != request.AccountID || ref.SourceID != request.SourceID {
			return Receipt{}, conflictFailure("reference_identity")
		}
		if newRevision, err = incrementRevision(ref.Revision); err != nil {
			return Receipt{}, err
		}
		if newResolver, err = incrementRevision(ref.ResolverRevision); err != nil {
			return Receipt{}, err
		}
	}
	now := a.clock().UTC()
	maxGrantRevision := int64(0)
	err = a.state.mutate(true, func(d *durable, _ map[string]map[int64]generationRow) error {
		d.refs[request.ReferenceID] = storedReference{ReferenceID: request.ReferenceID, AccountID: request.AccountID, SourceID: request.SourceID, Enabled: request.Enabled, Revision: newRevision, ResolverRevision: newResolver, State: "registered"}
		old := d.grants[request.ReferenceID]
		grants := make(map[string]storedGrant, len(request.Grants))
		for _, grant := range request.Grants {
			revision := int64(1)
			if prior, ok := old[grantKey(grant.RouteInstanceID, grant.Mode)]; ok {
				var incrementErr error
				if revision, incrementErr = incrementRevision(prior.Revision); incrementErr != nil {
					return incrementErr
				}
			}
			if revision > maxGrantRevision {
				maxGrantRevision = revision
			}
			grants[grantKey(grant.RouteInstanceID, grant.Mode)] = storedGrant{Grant: grant, Revision: revision}
		}
		d.grants[request.ReferenceID] = grants
		return nil
	})
	if err != nil {
		return Receipt{}, err
	}
	a.log.Info("credential reference registered", "credential_reference_id", request.ReferenceID, "account_id", request.AccountID, "source_id", request.SourceID, "created", creating, "grants", len(request.Grants), "reference_revision", newRevision)
	receipt := a.receipt("register_reference", request.CommandID, request.ConfigRevision, now)
	receipt.ReferenceID, receipt.AccountID, receipt.SourceID, receipt.ReferenceRevision, receipt.GrantRevision, receipt.Outcome = request.ReferenceID, request.AccountID, request.SourceID, newRevision, maxGrantRevision, "registered"
	return receipt, nil
}
