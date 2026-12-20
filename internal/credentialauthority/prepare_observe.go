package credentialauthority

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PrepareActivation performs source observation and generation
// prediction without mutating durable state.
func (a *Authority) prepareActivationOne(ctx context.Context, plan ActivationPlan) (prepared *PreparedCredential, err error) {
	plan = cloneActivationPlan(plan)
	defer func() {
		if err != nil {
			a.logRequalificationFailure(plan, 0, err)
		}
	}()
	if err := a.validateActivationPlan(plan); err != nil {
		return nil, err
	}
	a.mu.RLock()
	qualifications := make(map[string]CredentialQualification, len(a.qualifications))
	for k, v := range a.qualifications {
		qualifications[k] = v
	}
	a.mu.RUnlock()
	qualification, ok := qualifications[plan.Target.ExpectedCredentialClass]
	if !ok {
		if a.log != nil {
			a.log.Error("credential class qualification is absent", "route_type", plan.Target.RouteTypeID,
				"credential_class", plan.Target.ExpectedCredentialClass, "reference_id", plan.Target.ReferenceID)
		}
		return nil, prepareHold(HoldChildMutationFence, HoldCauseCredentialHold, "credential class qualification is absent")
	}

	if err := a.open(); err != nil {
		return nil, prepareUnavailable("authority_closed")
	}

	state, err := a.readActivationState(ctx, a.state, plan)
	if err != nil {
		return nil, err
	}
	// Ruling B: a trusted local credential file rotates on the vendor's schedule,
	// not this authority's, so no historical pin is enforced against it and an
	// explicit requalification of it is a no-op. See trusted_local_source.go.
	plan = a.relaxTrustedLocalPlan(plan, state.sourceAfter)
	sourceBefore, sourceAfter, sourceBeforeExists := state.sourceBefore, state.sourceAfter, state.sourceBeforeExists
	referenceBefore, referenceAfter, referenceBeforeExists := state.referenceBefore, state.referenceAfter, state.referenceBeforeExists
	grantBefore, grantAfter, grantBeforeExists := state.grantBefore, state.grantAfter, state.grantBeforeExists
	selected, maxGeneration := state.selected, state.maxGeneration
	if plan.RequalifyCurrent && (selected == nil || selected.Generation != *plan.Target.ExpectedGeneration ||
		selected.SourceID != sourceAfter.SourceID || selected.ResolverRevision != referenceBefore.ResolverRevision ||
		selected.AuthClass != qualification.ExpectedAuthClass || selected.Outcome != string(seam.CredentialResolved)) {
		return nil, prepareHold(HoldHistoricalGeneration, HoldCauseRequalifyUnavailable, "the retained credential generation is not qualified for requalification")
	}
	var subjectPinBefore storedSubjectPin
	var subjectPinBeforeFound, subjectPinBeforeRead bool
	// Retired durable pins are not read or qualified at activation.

	adapterSource := sourceAfter
	a.mu.RLock()
	adapter := a.adapters[adapterSource.Kind]
	a.mu.RUnlock()
	if adapter == nil {
		return nil, prepareUnavailable("source_adapter_missing")
	}
	observed, err := adapter.Resolve(ctx, adapterSource)
	defer func() { wipeFingerprintInput(observed.PrivateFingerprintInput) }()
	if err != nil {
		return nil, prepareFailure(sourceObservationError(err), "unavailable", "")
	}
	if observed.Subject != nil {
		copied := *observed.Subject
		observed.Subject = &copied
	}
	if observed.Outcome != seam.CredentialResolved {
		if observed.Outcome == seam.CredentialRejected {
			return nil, prepareFailure(authRejectedFailure(), "rejected", "")
		}
		return nil, prepareUnavailable("credential_observation_unavailable")
	}
	if observed.MutationOwner != OwnershipVendorObserver {
		return nil, prepareHold(HoldAnthropicVendorWrite, HoldCauseCredentialHold, "credential observation did not prove the explicit vendor observer lane")
	}
	if observed.ExpiresAt != nil && !observed.ExpiresAt.After(a.clock()) {
		return nil, prepareUnavailable("credential_observation_expired")
	}
	if observed.Handle == nil || observed.Handle.AuthClass() != qualification.ExpectedAuthClass || observed.EffectiveAuthClass != qualification.ExpectedAuthClass {
		return nil, prepareFailure(wrongLaneFailure(), "wrong_lane", "")
	}

	// Credential generations follow the configured source revision and auth
	// lane. Secret-derived fingerprints and their platform key are not required.
	fingerprint := disabledFingerprintValue
	keyID := disabledFingerprintKeyID

	generationCause := "selected_generation"
	if selected == nil {
		selected, generationCause = a.readAtUseRetainedGeneration(plan, state, observed, qualification.ExpectedAuthClass)
	}
	matching := !plan.RequalifyCurrent && !plan.forceNewSubject && selected != nil && selected.SourceID == sourceAfter.SourceID &&
		selected.SourceRevision == sourceAfter.Revision && selected.ReferenceRevision == referenceAfter.Revision &&
		selected.AuthClass == qualification.ExpectedAuthClass && selected.Outcome == string(seam.CredentialResolved)
	if plan.Target.HistoricalGeneration != nil && !matching {
		return nil, prepareHold(HoldHistoricalGeneration, HoldCauseMaterialChanged, "the requested credential generation no longer matches observed identity")
	}
	generation := int64(0)
	insertGeneration := !matching
	resolverRevision := referenceAfter.ResolverRevision
	if matching {
		generation = selected.Generation
		// A retained generation keeps its recorded identity fields. Pre-polish
		// generations may have a platform fingerprint; no new fingerprint is
		// computed or checked, but the durable row must still match at commit.
		fingerprint = selected.Fingerprint
		keyID = selected.FingerprintKeyID
	} else {
		generation = maxGeneration + 1
		resolverRevision, err = incrementRevision(referenceAfter.ResolverRevision)
		if err != nil {
			return nil, err
		}
		if selected != nil {
			generationCause = "selected_generation_changed"
		}
	}
	a.logGenerationDecision(plan, sourceAfter, referenceAfter, generation, matching, generationCause)
	handle, _, _, err := wrapHandle(observed.Handle, plan.Target.ReferenceID, generation, qualification)
	if err != nil {
		return nil, prepareFailure(wrongLaneFailure(), "wrong_lane", "")
	}
	referenceFinal := referenceAfter
	referenceFinal.ResolverRevision = resolverRevision
	referenceFinal.Generation = &generation
	referenceFinal.State = "resolved"
	return &preparedCredential{
		authority: a, plan: plan, sourceBefore: sourceBefore, sourceAfter: sourceAfter, sourceBeforeExists: sourceBeforeExists,
		referenceBefore: referenceBefore, referenceAfter: referenceFinal, referenceBeforeExists: referenceBeforeExists,
		grantBefore: grantBefore, grantAfter: grantAfter, grantBeforeExists: grantBeforeExists,
		selected: selected, observed: observed, bindingHandle: handle, qualification: qualification, fingerprint: fingerprint, keyID: keyID,
		generation: generation, resolverRevision: resolverRevision, insertGeneration: insertGeneration, state: preparedOpen, subjectPinBefore: subjectPinBefore, subjectPinBeforeFound: subjectPinBeforeFound, subjectPinBeforeRead: subjectPinBeforeRead,
	}, nil
}
