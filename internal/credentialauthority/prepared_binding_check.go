package credentialauthority

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// CheckPreparedBindingTx verifies one candidate route against the exact
// post-Apply state. A prepared reference may authorize sibling
// routes, so the requested route's grant is queried independently.
func (a *Authority) CheckPreparedBindingTx(ctx context.Context, _ *ledger.WriteTx, p *PreparedCredential, target ResolveTarget) error {
	if err := a.validateMutationTx(nil); err != nil {
		return err
	}
	if p == nil {
		return validationFailure("prepared_missing")
	}
	if p.authority != a {
		return conflictFailure("prepared_authority")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != preparedApplied {
		switch p.state {
		case preparedOpen:
			return conflictFailure("prepared_not_applied")
		case preparedDiscarded:
			return unavailableFailure("prepared_discarded")
		case preparedUnknown:
			return conflictFailure("prepared_commit_unknown")
		case preparedCommitted:
			return conflictFailure("prepared_already_committed")
		default:
			return validationFailure("prepared_state")
		}
	}
	if p.generation <= 0 || p.resolverRevision <= 0 {
		return conflictFailure("prepared_identity")
	}
	if err := a.checkPreparedSubjectTx(ctx, nil, p); err != nil {
		return err
	}
	if err := validatePreparedTarget(target, p); err != nil {
		return err
	}
	source, err := readSource(ctx, a.state, p.sourceAfter.SourceID)
	if err != nil {
		return storageFailure("prepared_source_lookup")
	}
	if source != p.sourceAfter {
		return conflictFailure("prepared_source_changed")
	}
	ref, err := readReference(ctx, a.state, p.plan.Target.ReferenceID)
	if err != nil {
		return storageFailure("prepared_reference_lookup")
	}
	if !samePreparedReference(ref, p.referenceAfter) {
		return conflictFailure("prepared_reference_changed")
	}
	grant, ok := readTargetGrant(ctx, a.state, target.ReferenceID, target.RouteInstanceID, target.Mode)
	if !ok {
		return wrongLaneFailure()
	}
	if grant.RouteInstanceID != target.RouteInstanceID || grant.RouteTypeID != target.RouteTypeID ||
		grant.Mode != target.Mode || grant.ExpectedCredentialClass != target.ExpectedCredentialClass ||
		grant.Revision != target.ExpectedGrantRevision {
		return wrongLaneFailure()
	}
	row, err := readGeneration(ctx, a.state, ref.ReferenceID, p.generation)
	if err != nil {
		return storageFailure("prepared_generation_lookup")
	}
	expectedGenerationConfig := p.plan.ConfigRevision.String()
	if !p.insertGeneration {
		if p.selected == nil {
			return conflictFailure("prepared_generation_identity")
		}
		expectedGenerationConfig = p.selected.ConfigRevision
	}
	if row.Generation != p.generation || row.SourceID != source.SourceID ||
		row.SourceRevision != source.Revision || row.ReferenceRevision != ref.Revision ||
		row.ResolverRevision != ref.ResolverRevision || row.ConfigRevision != expectedGenerationConfig ||
		row.FingerprintKeyID != p.keyID || row.Fingerprint != p.fingerprint ||
		row.AuthClass != p.qualification.ExpectedAuthClass || row.Outcome != string(p.observed.Outcome) ||
		!samePreparedExpiry(row.ExpiresAt, p.observed.ExpiresAt) {
		return conflictFailure("prepared_generation_changed")
	}
	if row.ExpiresAt != nil && !row.ExpiresAt.After(a.clock()) {
		return unavailableFailure("credential_observation_expired")
	}
	return nil
}

func validatePreparedTarget(target ResolveTarget, p *PreparedCredential) error {
	if !bounded(target.ReferenceID, maxText) || target.ReferenceID != p.plan.Target.ReferenceID ||
		!bounded(target.AccountID, maxText) || target.AccountID != p.plan.Target.AccountID {
		return conflictFailure("prepared_reference_identity")
	}
	sourceID := target.SourceID
	if sourceID == "" {
		sourceID = p.sourceAfter.SourceID
	}
	if !bounded(sourceID, maxText) || sourceID != p.sourceAfter.SourceID {
		return conflictFailure("prepared_source_identity")
	}
	if !bounded(target.RouteInstanceID, maxText) || !bounded(target.RouteTypeID, maxText) ||
		!bounded(target.ExpectedCredentialClass, maxText) || !target.Mode.Valid() {
		return validationFailure("prepared_binding_coordinates")
	}
	if target.ExpectedSourceRevision != 0 && target.ExpectedSourceRevision != p.sourceAfter.Revision {
		return conflictFailure("prepared_source_revision")
	}
	if target.ExpectedReferenceRevision != 0 && target.ExpectedReferenceRevision != p.referenceAfter.Revision {
		return conflictFailure("prepared_reference_revision")
	}
	if target.ExpectedGrantRevision <= 0 {
		return validationFailure("prepared_grant_revision")
	}
	if target.ExpectedGeneration != nil && *target.ExpectedGeneration != p.generation {
		return conflictFailure("prepared_generation")
	}
	if target.HistoricalGeneration != nil && *target.HistoricalGeneration != p.generation {
		return conflictFailure("prepared_historical_generation")
	}
	if target.ExpectedCredentialClass != p.plan.Target.ExpectedCredentialClass {
		return wrongLaneFailure()
	}
	return nil
}

func samePreparedReference(left, right storedReference) bool {
	return left.ReferenceID == right.ReferenceID && left.AccountID == right.AccountID &&
		left.SourceID == right.SourceID && left.State == right.State && left.Enabled == right.Enabled &&
		left.Revision == right.Revision && left.ResolverRevision == right.ResolverRevision &&
		sameGenerationPointer(left.Generation, right.Generation)
}

func samePreparedExpiry(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Equal(*right)
}
