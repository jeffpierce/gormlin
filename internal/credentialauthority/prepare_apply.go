package credentialauthority

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ApplyPreparedTx applies a prepared plan to the caller-owned transaction. It
// never commits, rolls back, performs external IO, or logs success; the caller
// must roll back the whole transaction after any error.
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
	if err := a.checkPreparedSubjectTx(ctx, tx, p); err != nil {
		return Receipt{}, err
	}
	if err := a.checkPreparedPreState(ctx, tx, p); err != nil {
		return Receipt{}, err
	}
	if p.plan.Enroll != nil {
		if _, err := a.EnrollSourceTx(ctx, tx, *p.plan.Enroll); err != nil {
			a.logPreparedMutationFailure(p, "enroll_source", p.plan.Enroll.CommandID, err)
			return Receipt{}, err
		}
	}
	if p.plan.Replace != nil {
		if _, err := a.ReplaceSourceTx(ctx, tx, *p.plan.Replace); err != nil {
			a.logPreparedMutationFailure(p, "replace_source", p.plan.Replace.CommandID, err)
			return Receipt{}, err
		}
	}
	if p.plan.Register != nil {
		if _, err := a.RegisterReferenceTx(ctx, tx, *p.plan.Register); err != nil {
			a.logPreparedMutationFailure(p, "register_reference", p.plan.Register.CommandID, err)
			return Receipt{}, err
		}
	}
	if err := a.checkPreparedPostState(ctx, tx, p); err != nil {
		return Receipt{}, err
	}

	if p.insertGeneration {
		var maxGeneration int64
		if err := tx.QueryRow(ctx, "SELECT COALESCE(MAX(generation),0) FROM credential_generations WHERE credential_reference_id=?", p.plan.Target.ReferenceID).Scan(&maxGeneration); err != nil {
			return Receipt{}, storageFailure("generation_lookup")
		}
		if maxGeneration != p.generation-1 {
			return Receipt{}, conflictFailure("generation_prediction")
		}
		now := a.clock().UTC()
		evidence, _ := json.Marshal(map[string]any{"source_kind": p.sourceAfter.Kind, "stable_identity": true, "pin_id": p.pinID, "pin_revision": p.pinRevision})
		if _, err := tx.Exec(ctx, "INSERT INTO credential_generations(credential_reference_id,generation,source_id,source_revision,reference_revision,config_revision,fingerprint_key_id,fingerprint,resolver_revision,effective_auth_class,outcome,resolved_at,expires_at,evidence_json,pin_id,pin_revision) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)", p.plan.Target.ReferenceID, p.generation, p.sourceAfter.SourceID, p.sourceAfter.Revision, p.referenceAfter.Revision, p.plan.ConfigRevision.String(), p.keyID, p.fingerprint, p.resolverRevision, p.qualification.ExpectedAuthClass, string(p.observed.Outcome), now.Format(time.RFC3339Nano), nullableTime(p.observed.ExpiresAt), string(evidence), nullableString(p.pinID), nullableInt64(p.pinRevision)); err != nil {
			return Receipt{}, storageFailure("generation_insert")
		}
		var updateResult interface{ RowsAffected() (int64, error) }
		if p.plan.RequalifyCurrent {
			oldGeneration := *p.plan.Target.ExpectedGeneration
			updateResult, err = tx.Exec(ctx, "UPDATE credential_references SET current_generation=?,resolver_revision=?,state='resolved',updated_at=? WHERE credential_reference_id=? AND revision=? AND current_generation=?", p.generation, p.resolverRevision, now.Format(time.RFC3339Nano), p.plan.Target.ReferenceID, p.referenceAfter.Revision, oldGeneration)
		} else {
			updateResult, err = tx.Exec(ctx, "UPDATE credential_references SET current_generation=?,resolver_revision=?,state='resolved',updated_at=? WHERE credential_reference_id=? AND revision=?", p.generation, p.resolverRevision, now.Format(time.RFC3339Nano), p.plan.Target.ReferenceID, p.referenceAfter.Revision)
		}
		if err != nil {
			return Receipt{}, storageFailure("generation_select")
		}
		rows, err := updateResult.RowsAffected()
		if err != nil {
			return Receipt{}, storageFailure("generation_select")
		}
		if rows != 1 {
			return Receipt{}, conflictFailure("generation_select")
		}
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
	if err := insertResolutionReceipt(ctx, tx, receipt); err != nil {
		return Receipt{}, err
	}
	p.receipt = receipt
	p.state = preparedApplied
	return receipt, nil
}

func (a *Authority) checkPreparedPreState(ctx context.Context, tx *ledger.WriteTx, p *PreparedCredential) error {
	source, sourceErr := readSource(ctx, tx, p.sourceAfter.SourceID)
	if p.sourceBeforeExists {
		if sourceErr != nil || source.Revision != p.sourceBefore.Revision || source.AccountID != p.sourceBefore.AccountID {
			return conflictFailure("source_prepare_revision")
		}
	} else if sourceErr == nil {
		return conflictFailure("source_prepare_exists")
	}
	ref, refErr := readReference(ctx, tx, p.plan.Target.ReferenceID)
	if p.referenceBeforeExists {
		if refErr != nil || ref.Revision != p.referenceBefore.Revision || ref.ResolverRevision != p.referenceBefore.ResolverRevision || !sameGenerationPointer(ref.Generation, p.referenceBefore.Generation) {
			return conflictFailure("reference_prepare_revision")
		}
	} else if refErr == nil {
		return conflictFailure("reference_prepare_exists")
	}
	if p.plan.Register == nil && p.grantBeforeExists {
		grant, ok := readTargetGrant(ctx, tx, p.plan.Target.ReferenceID, p.plan.Target.RouteInstanceID, p.plan.Target.Mode)
		if !ok || grant.Revision != p.grantBefore.Revision {
			return conflictFailure("grant_prepare_revision")
		}
	}
	return nil
}

func (a *Authority) checkPreparedPostState(ctx context.Context, tx *ledger.WriteTx, p *PreparedCredential) error {
	source, err := readSource(ctx, tx, p.sourceAfter.SourceID)
	if err != nil || source != p.sourceAfter {
		return conflictFailure("source_plan_post_state")
	}
	ref, err := readReference(ctx, tx, p.plan.Target.ReferenceID)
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
	grant, ok := readTargetGrant(ctx, tx, p.plan.Target.ReferenceID, p.plan.Target.RouteInstanceID, p.plan.Target.Mode)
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
