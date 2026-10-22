package credentialauthority

import (
	"context"
	"database/sql"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

func (a *Authority) ApplySubjectPinsTx(ctx context.Context, tx *ledger.WriteTx, b *PreparedActivationBatch) error {
	if err := a.validateMutationTx(tx); err != nil {
		return err
	}
	if err := b.validateOwner(a); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state != SubjectQualified {
		return conflictFailure("subject_batch_state")
	}
	for _, p := range b.credentials {
		if p.observed.ExpiresAt != nil && !p.observed.ExpiresAt.After(a.clock()) {
			return unavailableFailure("credential_observation_expired")
		}
	}

	for _, p := range b.credentials {
		p.mu.Lock()
		p.subjectApplied = true
		p.mu.Unlock()
	}
	b.appliedTx = tx
	b.state = SubjectApplied
	return nil
}

const timeRFC3339Nano = "2006-01-02T15:04:05.999999999Z07:00"

func (a *Authority) ApplyPreparedBatchTx(ctx context.Context, tx *ledger.WriteTx, b *PreparedActivationBatch) ([]Receipt, error) {
	if err := a.ApplySubjectPinsTx(ctx, tx, b); err != nil {
		return nil, err
	}
	receipts := make([]Receipt, 0, len(b.credentials))
	for _, p := range b.credentials {
		r, err := a.ApplyPreparedTx(ctx, tx, p)
		if err != nil {
			return nil, err
		}
		receipts = append(receipts, r)
	}
	return receipts, nil
}

func (a *Authority) CheckPreparedBatchRead(ctx context.Context, tx *ledger.ReadTx, b *PreparedActivationBatch, committed bool) error {
	if a == nil || tx == nil || !tx.BelongsTo(a.ledger) {
		return storageFailure("subject_read_transaction_owner")
	}
	if err := b.validateOwner(a); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.readbackAuthorized = false
	b.readbackCommitted = false
	a.mu.RLock()
	closed := a.closed
	a.mu.RUnlock()
	if closed {
		return unavailableFailure("authority_closed")
	}
	if b.state != SubjectUnknown && b.state != SubjectApplied && b.state != SubjectQualified {
		return conflictFailure("subject_batch_read_state")
	}

	for _, p := range b.credentials {
		if err := a.checkPreparedChildRead(ctx, tx, p, committed); err != nil {
			return err
		}
	}
	b.readbackAuthorized = true
	b.readbackCommitted = committed
	return nil
}

func sameGenerationRow(left, right *generationRow) bool {
	if left == nil || right == nil {
		return false
	}
	return left.Generation == right.Generation && left.SourceID == right.SourceID && left.SourceRevision == right.SourceRevision && left.ReferenceRevision == right.ReferenceRevision && left.ResolverRevision == right.ResolverRevision && left.ConfigRevision == right.ConfigRevision && left.FingerprintKeyID == right.FingerprintKeyID && left.Fingerprint == right.Fingerprint && left.AuthClass == right.AuthClass && left.Outcome == right.Outcome && samePreparedExpiry(left.ExpiresAt, right.ExpiresAt)
}

func samePreparedGenerationRow(row *generationRow, p *PreparedCredential) bool {
	if row == nil || p == nil {
		return false
	}
	config := p.plan.ConfigRevision.String()
	if !p.insertGeneration && p.selected != nil {
		config = p.selected.ConfigRevision
	}
	want := &generationRow{Generation: p.generation, SourceID: p.sourceAfter.SourceID, SourceRevision: p.sourceAfter.Revision, ReferenceRevision: p.referenceAfter.Revision, ResolverRevision: p.resolverRevision, ConfigRevision: config, FingerprintKeyID: p.keyID, Fingerprint: p.fingerprint, AuthClass: p.qualification.ExpectedAuthClass, Outcome: string(p.observed.Outcome), ExpiresAt: p.observed.ExpiresAt, PinID: p.pinID, PinRevision: p.pinRevision}
	return sameGenerationRow(row, want)
}
func (a *Authority) checkPreparedChildRead(ctx context.Context, tx *ledger.ReadTx, p *PreparedCredential, committed bool) error {
	sourceWant := p.sourceAfter
	if !committed && !p.sourceBeforeExists {
		if _, err := readSource(ctx, tx, p.sourceAfter.SourceID); err != sql.ErrNoRows {
			return conflictFailure("source_prior_mismatch")
		}
	} else if !committed {
		sourceWant = p.sourceBefore
	}
	if got, err := readSource(ctx, tx, p.sourceAfter.SourceID); committed || p.sourceBeforeExists {
		if err != nil || got != sourceWant {
			return conflictFailure("source_readback")
		}
	}
	refWant := p.referenceAfter
	if !committed && !p.referenceBeforeExists {
		if _, err := readReference(ctx, tx, p.plan.Target.ReferenceID); err != sql.ErrNoRows {
			return conflictFailure("reference_prior_mismatch")
		}
	} else if !committed {
		refWant = p.referenceBefore
	}
	if got, err := readReference(ctx, tx, p.plan.Target.ReferenceID); committed || p.referenceBeforeExists {
		if err != nil || !samePreparedReference(got, refWant) {
			return conflictFailure("reference_readback")
		}
	}
	grantWant := p.grantAfter
	if !committed && !p.grantBeforeExists {
		_, ok := readTargetGrant(ctx, tx, p.plan.Target.ReferenceID, p.plan.Target.RouteInstanceID, p.plan.Target.Mode)
		if ok {
			return conflictFailure("grant_prior_mismatch")
		}
	} else if !committed {
		grantWant = p.grantBefore
	}
	if got, ok := readTargetGrant(ctx, tx, p.plan.Target.ReferenceID, p.plan.Target.RouteInstanceID, p.plan.Target.Mode); committed || p.grantBeforeExists {
		if !ok || got != grantWant {
			return conflictFailure("grant_readback")
		}
	}
	if committed {
		row, err := readGeneration(ctx, tx, p.plan.Target.ReferenceID, p.generation)
		if err != nil || !samePreparedGenerationRow(row, p) {
			return conflictFailure("generation_readback")
		}
	} else if p.insertGeneration {
		if _, err := readGeneration(ctx, tx, p.plan.Target.ReferenceID, p.generation); err != sql.ErrNoRows {
			return conflictFailure("generation_prior_mismatch")
		}
		if p.selected != nil {
			prior, err := readGeneration(ctx, tx, p.plan.Target.ReferenceID, p.selected.Generation)
			if err != nil || !sameGenerationRow(prior, p.selected) {
				return conflictFailure("generation_prior_mismatch")
			}
		}
	} else {
		row, err := readGeneration(ctx, tx, p.plan.Target.ReferenceID, p.generation)
		if err != nil || !samePreparedGenerationRow(row, p) {
			return conflictFailure("generation_prior_mismatch")
		}
	}
	return nil
}
