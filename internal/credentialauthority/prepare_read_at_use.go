package credentialauthority

import "github.com/jeffpierce/gormlin/internal/seam"

// readAtUseRetainedGeneration names the reference's current generation when a
// read-at-use source (trusted_local_source.go) is unchanged since that
// generation was recorded in this process. readActivationState never selects a
// generation for these sources, because Ruling B makes token rotation
// invisible, so without this every activation minted max+1 for an unchanged
// credential and a route resource built by an earlier activation no longer
// matched it (route_credential_generation_changed).
//
// Unchanged means: the plan mutates no source or reference, the reference
// points at a recorded generation with the same source, source revision,
// reference revision and auth lane, that generation resolved, the observed
// expiry is the recorded one and no account subject was observed (a subject
// is identity this row does not record, so that observation still mints).
// The returned cause is a bounded diagnostic word.
func (a *Authority) readAtUseRetainedGeneration(plan ActivationPlan, state preparedObservationState,
	observed ObservedCredential, authClass seam.AuthClass) (*generationRow, string) {
	switch {
	case plan.Enroll != nil || plan.Replace != nil || plan.Register != nil:
		return nil, "source_or_reference_mutation"
	case plan.forceNewSubject:
		return nil, "new_subject_forced"
	case state.referenceBefore.Generation == nil:
		return nil, "no_current_generation"
	case !ReadAtUseSourceKind(state.sourceAfter.Kind):
		return nil, "not_read_at_use"
	case observed.Subject != nil:
		return nil, "subject_observed"
	}
	row, err := a.state.generation(plan.Target.ReferenceID, *state.referenceBefore.Generation)
	if err != nil {
		return nil, "current_generation_missing"
	}
	switch {
	case row.SourceID != state.sourceAfter.SourceID:
		return nil, "source_changed"
	case row.SourceRevision != state.sourceAfter.Revision:
		return nil, "source_revision_changed"
	case row.ReferenceRevision != state.referenceAfter.Revision:
		return nil, "reference_revision_changed"
	case row.AuthClass != authClass:
		return nil, "auth_lane_changed"
	case row.Outcome != string(seam.CredentialResolved):
		return nil, "prior_generation_unresolved"
	case !samePreparedExpiry(row.ExpiresAt, observed.ExpiresAt):
		return nil, "expiry_changed"
	}
	return row, "unchanged_read_at_use_source"
}

// logGenerationDecision records why an activation kept or minted a credential
// generation, at the decision point.
func (a *Authority) logGenerationDecision(plan ActivationPlan, source SourceRecord, reference storedReference,
	generation int64, kept bool, cause string) {
	if a == nil || a.log == nil {
		return
	}
	decision := "minted"
	if kept {
		decision = "kept"
	}
	a.log.Debug("credential generation decided", "module", "credential",
		"credential_reference_id", safeLogID(plan.Target.ReferenceID), "account_id", safeLogID(plan.Target.AccountID),
		"source_id", safeLogID(source.SourceID), "source_kind", source.Kind, "source_revision", source.Revision,
		"reference_revision", reference.Revision, "config_revision", safeLogID(plan.ConfigRevision.String()),
		"generation", generation, "decision", decision, "cause", cause)
}
