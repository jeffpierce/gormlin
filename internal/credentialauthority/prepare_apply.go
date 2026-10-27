package credentialauthority

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ApplyPreparedTx applies a prepared plan to the in-process state and
// settings.json. The transaction argument is retired (always nil from callers;
// it only identifies the batch that applied). It performs no external IO and
// logs no success.
func (a *Authority) ApplyPreparedTx(ctx context.Context, tx *ledger.WriteTx, p *PreparedCredential) (receipt Receipt, err error) {
	defer func() {
		if err != nil && p != nil {
			a.logRequalificationFailure(p.plan, p.generation, err)
		}
	}()
	if err := a.validateMutationTx(tx); err != nil {
		return Receipt{}, err
	}
	if p == nil {
		return Receipt{}, validationFailure("prepared_missing")
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if p.authority != a {
		return Receipt{}, conflictFailure("prepared_authority")
	}
	if p.subjectBatch != nil {
		batch := p.subjectBatch
		batch.mu.Lock()
		batchState := batch.state
		atomic := batch.requiresAtomicApply
		appliedTx := batch.appliedTx
		allowed := (batchState == SubjectQualified && !atomic && p.subjectMode != PinInitial) || (batchState == SubjectApplied && appliedTx == tx)
		if !allowed {
			batch.mu.Unlock()
			return Receipt{}, conflictFailure("subject_batch_application_required")
		}
		p.mu.Lock()
		batch.mu.Unlock()
	} else {
		p.mu.Lock()
	}
	defer p.mu.Unlock()
	if p.state != preparedOpen {
		return Receipt{}, p.failState()
	}
	if p.observed.ExpiresAt != nil && !p.observed.ExpiresAt.After(a.clock()) {
		return Receipt{}, prepareUnavailable("credential_observation_expired")
	}
	if err := a.checkPreparedSubjectTx(ctx, nil, p); err != nil {
		return Receipt{}, err
	}
	if err := a.checkPreparedPreState(ctx, p); err != nil {
		return Receipt{}, err
	}
	if p.plan.Enroll != nil {
		if _, err := a.enrollSource(ctx, *p.plan.Enroll); err != nil {
			a.logPreparedMutationFailure(p, "enroll_source", p.plan.Enroll.CommandID, err)
			return Receipt{}, err
		}
	}
	if p.plan.Replace != nil {
		if _, err := a.replaceSource(ctx, *p.plan.Replace); err != nil {
			a.logPreparedMutationFailure(p, "replace_source", p.plan.Replace.CommandID, err)
			return Receipt{}, err
		}
	}
	if p.plan.Register != nil {
		if _, err := a.registerReference(ctx, *p.plan.Register); err != nil {
			a.logPreparedMutationFailure(p, "register_reference", p.plan.Register.CommandID, err)
			return Receipt{}, err
		}
	}
	if err := a.checkPreparedPostState(ctx, p); err != nil {
		return Receipt{}, err
	}

	if p.insertGeneration {
		now := a.clock().UTC()
		ref := p.plan.Target.ReferenceID
		err = a.state.mutate(false, func(d *durable, gens map[string]map[int64]generationRow) error {
			var maxGeneration int64
			for n := range gens[ref] {
				if n > maxGeneration {
					maxGeneration = n
				}
			}
			if maxGeneration != p.generation-1 {
				return conflictFailure("generation_prediction")
			}
			r, ok := d.refs[ref]
			if !ok || r.Revision != p.referenceAfter.Revision {
				return conflictFailure("generation_select")
			}
			if p.plan.RequalifyCurrent && (r.Generation == nil || *r.Generation != *p.plan.Target.ExpectedGeneration) {
				return conflictFailure("generation_select")
			}
			if gens[ref] == nil {
				gens[ref] = map[int64]generationRow{}
			}
			gens[ref][p.generation] = generationRow{Generation: p.generation, SourceID: p.sourceAfter.SourceID, SourceRevision: p.sourceAfter.Revision, ReferenceRevision: p.referenceAfter.Revision, ConfigRevision: p.plan.ConfigRevision.String(), FingerprintKeyID: p.keyID, Fingerprint: p.fingerprint, ResolverRevision: p.resolverRevision, AuthClass: p.qualification.ExpectedAuthClass, Outcome: string(p.observed.Outcome), ExpiresAt: p.observed.ExpiresAt, PinID: p.pinID, PinRevision: p.pinRevision}
			generation := p.generation
			r.Generation, r.ResolverRevision, r.State = &generation, p.resolverRevision, "resolved"
			d.refs[ref] = r
			_ = now
			return nil
		})
		if err != nil {
			return Receipt{}, err
		}
		a.log.Debug("credential generation recorded", "credential_reference_id", ref, "generation", p.generation, "source_id", p.sourceAfter.SourceID, "requalify", p.plan.RequalifyCurrent)
	}
	now := a.clock().UTC()
	generation := p.generation
	action := "resolve"
	if p.plan.RequalifyCurrent {
		action = "requalify"
	}
	receipt = a.receipt(action, "", p.plan.ConfigRevision, now)
	receipt.ReferenceID, receipt.AccountID, receipt.SourceID = p.plan.Target.ReferenceID, p.plan.Target.AccountID, p.sourceAfter.SourceID
	receipt.RouteInstanceID, receipt.RouteTypeID = p.plan.Target.RouteInstanceID, p.plan.Target.RouteTypeID
	receipt.SourceRevision, receipt.ReferenceRevision, receipt.GrantRevision = p.sourceAfter.Revision, p.referenceAfter.Revision, p.grantAfter.Revision
	receipt.Generation, receipt.ResolverRevision, receipt.EffectiveAuthClass, receipt.Outcome, receipt.ObservationID, receipt.ExpiresAt = &generation, p.resolverRevision, p.qualification.ExpectedAuthClass, string(p.observed.Outcome), string(seam.NewOpaqueID()), p.observed.ExpiresAt
	receipt.PinID, receipt.PinRevision = p.pinID, p.pinRevision
	a.noteResolution(receipt)
	p.receipt = receipt
	p.state = preparedApplied
	return receipt, nil
}

func (a *Authority) checkPreparedPreState(ctx context.Context, p *PreparedCredential) error {
	source, sourceErr := readSource(ctx, a.state, p.sourceAfter.SourceID)
	if p.sourceBeforeExists {
		if sourceErr != nil || source.Revision != p.sourceBefore.Revision || source.AccountID != p.sourceBefore.AccountID {
			return conflictFailure("source_prepare_revision")
		}
	} else if sourceErr == nil {
		return conflictFailure("source_prepare_exists")
	}
	ref, refErr := readReference(ctx, a.state, p.plan.Target.ReferenceID)
	if p.referenceBeforeExists {
		if refErr != nil || ref.Revision != p.referenceBefore.Revision || ref.ResolverRevision != p.referenceBefore.ResolverRevision || !sameGenerationPointer(ref.Generation, p.referenceBefore.Generation) {
			return conflictFailure("reference_prepare_revision")
		}
	} else if refErr == nil {
		return conflictFailure("reference_prepare_exists")
	}
	if p.plan.Register == nil && p.grantBeforeExists {
		grant, ok := readTargetGrant(ctx, a.state, p.plan.Target.ReferenceID, p.plan.Target.RouteInstanceID, p.plan.Target.Mode)
		if !ok || grant.Revision != p.grantBefore.Revision {
			return conflictFailure("grant_prepare_revision")
		}
	}
	return nil
}

func (a *Authority) checkPreparedPostState(ctx context.Context, p *PreparedCredential) error {
	source, err := readSource(ctx, a.state, p.sourceAfter.SourceID)
	if err != nil || source != p.sourceAfter {
		return conflictFailure("source_plan_post_state")
	}
	ref, err := readReference(ctx, a.state, p.plan.Target.ReferenceID)
	if err != nil {
		return conflictFailure("reference_plan_post_state")
	}
	expectedResolver := p.resolverRevision
	if p.insertGeneration {
		expectedResolver--
	}
	if ref.ReferenceID != p.referenceAfter.ReferenceID || ref.AccountID != p.referenceAfter.AccountID || ref.SourceID != p.referenceAfter.SourceID ||
		ref.Enabled != p.referenceAfter.Enabled || ref.Revision != p.referenceAfter.Revision || ref.ResolverRevision != expectedResolver {
		return conflictFailure("reference_plan_post_state")
	}
	grant, ok := readTargetGrant(ctx, a.state, p.plan.Target.ReferenceID, p.plan.Target.RouteInstanceID, p.plan.Target.Mode)
	if !ok || grant.RouteInstanceID != p.grantAfter.RouteInstanceID || grant.RouteTypeID != p.grantAfter.RouteTypeID ||
		grant.Mode != p.grantAfter.Mode || grant.ExpectedCredentialClass != p.grantAfter.ExpectedCredentialClass || grant.Revision != p.grantAfter.Revision {
		return wrongLaneFailure()
	}
	return nil
}

func finalizePrepared(p *PreparedCredential) (Resolved, error) {
	if p == nil {
		return Resolved{}, validationFailure("prepared_missing")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != preparedApplied && p.state != preparedCommitted {
		return Resolved{}, p.failState()
	}
	p.state = preparedCommitted
	if p.bindingHandle == nil {
		return Resolved{}, validationFailure("prepared_handle_missing")
	}
	var httpHandle seam.HTTPCredentialHandle
	var processHandle seam.ProcessCredentialHandle
	if value, ok := p.bindingHandle.(seam.HTTPCredentialHandle); ok {
		httpHandle = value
	}
	if value, ok := p.bindingHandle.(seam.ProcessCredentialHandle); ok {
		processHandle = value
	}
	return Resolved{Handle: p.bindingHandle, HTTP: httpHandle, Process: processHandle, Receipt: p.receipt}, nil
}
