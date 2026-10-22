package credentialauthority

import (
	"context"
	"database/sql"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// RegisterReferenceTx applies reference/grant registration to tx. Its receipt is provisional until the caller commits tx; on error the caller must roll back the whole transaction.
func (a *Authority) RegisterReferenceTx(ctx context.Context, tx *ledger.WriteTx, request RegisterReferenceRequest) (Receipt, error) {
	if err := a.validateMutationTx(tx); err != nil {
		return Receipt{}, err
	}
	if request.CommandID == "" {
		return Receipt{}, validationFailure("command_id_missing")
	}
	digest := func() (string, error) { return digestRequest("register_reference", request) }
	if receipt, replay, replayErr := replayAction(ctx, tx, request.CommandID, digest); replay || replayErr != nil {
		return receipt, replayErr
	}
	if err := validateCommandID(request.CommandID); err != nil {
		return Receipt{}, err
	}
	if err := validateReferenceRequest(request); err != nil {
		return Receipt{}, err
	}
	if err := a.validateConfig(ctx, tx, ConfigValidationRequest{Action: "register_reference", ConfigRevision: request.ConfigRevision, AccountID: request.AccountID, ReferenceID: request.ReferenceID, SourceID: request.SourceID, Grants: request.Grants, Enabled: &request.Enabled}); err != nil {
		return Receipt{}, err
	}
	source, err := readSource(ctx, tx, request.SourceID)
	if err != nil {
		return Receipt{}, storageFailure("source_lookup")
	}
	if source.AccountID != request.AccountID {
		return Receipt{}, conflictFailure("source_account_mismatch")
	}
	ref, refErr := readReference(ctx, tx, request.ReferenceID)
	creating := refErr == sql.ErrNoRows
	if refErr != nil && !creating {
		return Receipt{}, storageFailure("reference_lookup")
	}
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
		if _, err := incrementRevision(ref.Revision); err != nil {
			return Receipt{}, err
		}
		if _, err := incrementRevision(ref.ResolverRevision); err != nil {
			return Receipt{}, err
		}
	}
	oldRevisions, err := grantRevisions(ctx, tx, request.ReferenceID)
	if err != nil {
		return Receipt{}, storageFailure("grant_revision_lookup")
	}
	if oldRevisions == nil {
		oldRevisions = map[string]int64{}
	}
	now := a.clock().UTC()
	if creating {
		if _, err := tx.Exec(ctx, `INSERT INTO credential_references(credential_reference_id,account_id,source_id,enabled,revision,current_generation,resolver_revision,state,created_at,updated_at) VALUES(?,?,?,?,1,NULL,1,'registered',?,?)`, request.ReferenceID, request.AccountID, request.SourceID, boolInt(request.Enabled), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
			return Receipt{}, storageFailure("reference_insert")
		}
	} else if _, err := tx.Exec(ctx, `UPDATE credential_references SET enabled=?,revision=revision+1,current_generation=NULL,resolver_revision=resolver_revision+1,state='registered',updated_at=? WHERE credential_reference_id=? AND account_id=? AND source_id=? AND revision=?`, boolInt(request.Enabled), now.Format(time.RFC3339Nano), request.ReferenceID, request.AccountID, request.SourceID, request.ExpectedReferenceRevision); err != nil {
		return Receipt{}, storageFailure("reference_update")
	}
	if _, err := tx.Exec(ctx, `DELETE FROM credential_reference_grants WHERE credential_reference_id=?`, request.ReferenceID); err != nil {
		return Receipt{}, storageFailure("grant_replace")
	}
	maxGrantRevision := int64(0)
	for _, grant := range request.Grants {
		revision := int64(1)
		if prior, ok := oldRevisions[grant.RouteInstanceID+"\x00"+string(grant.Mode)]; ok {
			var incrementErr error
			revision, incrementErr = incrementRevision(prior)
			if incrementErr != nil {
				return Receipt{}, incrementErr
			}
		}
		if revision > maxGrantRevision {
			maxGrantRevision = revision
		}
		if _, err := tx.Exec(ctx, `INSERT INTO credential_reference_grants(credential_reference_id,route_instance_id,route_type_id,execution_mode,expected_credential_class,grant_revision) VALUES(?,?,?,?,?,?)`, request.ReferenceID, grant.RouteInstanceID, grant.RouteTypeID, grant.Mode, grant.ExpectedCredentialClass, revision); err != nil {
			return Receipt{}, storageFailure("grant_insert")
		}
	}
	newRevision := int64(1)
	if !creating {
		var incrementErr error
		newRevision, incrementErr = incrementRevision(ref.Revision)
		if incrementErr != nil {
			return Receipt{}, incrementErr
		}
	}
	receipt := a.receipt("register_reference", request.CommandID, request.ConfigRevision, now)
	receipt.ReferenceID, receipt.AccountID, receipt.SourceID, receipt.ReferenceRevision, receipt.GrantRevision, receipt.Outcome = request.ReferenceID, request.AccountID, request.SourceID, newRevision, maxGrantRevision, "registered"
	expected := int64(0)
	if !creating {
		expected = request.ExpectedReferenceRevision
	}
	if err := insertAction(ctx, tx, request.CommandID, digest, receipt, request.ConfigRevision, expected, now); err != nil {
		return Receipt{}, err
	}
	return receipt, nil
}
