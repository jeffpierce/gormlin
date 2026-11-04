package credentialauthority

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ActivationMetadata is the current, nonsecret authority snapshot needed to
// prepare a provider binding. It does not observe a source or qualify expiry;
// the caller must perform those later preparation checks.
type ActivationMetadata struct {
	Target           ResolveTarget
	ResolverRevision int64
	PinID            string
	PinRevision      int64
	SubjectNamespace SubjectNamespace
	// SourceKind is the resolved source's kind (source.Kind), so a caller can
	// test TrustedLocalSourceKind without a second read. It is metadata about
	// the source, not a fence: nothing here compares it against an expected
	// value the way the revision/generation fields do.
	SourceKind string
}

// ActivationMetadataResult preserves the exact target beside its own outcome.
// One unavailable source never aborts metadata reads for another route.
type ActivationMetadataResult struct {
	Target   ResolveTarget
	Metadata ActivationMetadata
	Err      error
}

// ReadActivationMetadataEach reads the in-process state without source
// I/O. Per-target failures remain local; a store failure is reported for
// each target so the caller can publish an honest per-route observation.
func (a *Authority) ReadActivationMetadataEach(ctx context.Context, targets []ResolveTarget) []ActivationMetadataResult {
	result := make([]ActivationMetadataResult, len(targets))
	for i, target := range targets {
		result[i].Target = target
	}
	if len(targets) == 0 {
		return result
	}
	if a == nil {
		for i := range result {
			result[i].Err = validationFailure("authority_missing")
		}
		return result
	}
	if err := a.open(); err != nil {
		for i := range result {
			result[i].Err = err
		}
		return result
	}
	seen := map[string]bool{}
	for i, target := range targets {
		row := &result[i]
		row.Err = validateMetadataTarget(target)
		key := target.ReferenceID + "\x00" + target.RouteInstanceID + "\x00" + string(target.Mode)
		if row.Err == nil && seen[key] {
			row.Err = conflictFailure("metadata_duplicate_target")
		}
		seen[key] = true
		if row.Err == nil {
			row.Metadata, row.Err = a.readActivationMetadataTarget(ctx, target)
		}
		a.noteMetadataOutcome(target, row.Err)
	}
	if a.log != nil {
		a.log.Debug("credential activation metadata read", "module", "credential", "target_count", len(targets))
	}
	return result
}

// ReadActivationMetadata retains the all-or-nothing read API for consumers
// that explicitly need it. Runtime activation uses the per-target variant.
func (a *Authority) ReadActivationMetadata(ctx context.Context, targets []ResolveTarget) ([]ActivationMetadata, error) {
	result := make([]ActivationMetadata, 0, len(targets))
	for _, row := range a.ReadActivationMetadataEach(ctx, targets) {
		if row.Err != nil {
			return nil, row.Err
		}
		result = append(result, row.Metadata)
	}
	return result, nil
}

func validateMetadataTarget(target ResolveTarget) error {
	if !bounded(target.ReferenceID, maxText) || !bounded(target.SourceID, maxText) ||
		!bounded(target.AccountID, maxText) || !bounded(target.RouteInstanceID, maxText) ||
		!bounded(target.RouteTypeID, maxText) || !bounded(target.ExpectedCredentialClass, maxText) ||
		!target.Mode.Valid() {
		return validationFailure("metadata_target_coordinates")
	}
	return nil
}

func (a *Authority) readActivationMetadataTarget(ctx context.Context, target ResolveTarget) (ActivationMetadata, error) {
	ref, err := readReference(ctx, a.state, target.ReferenceID)
	if err != nil {
		return ActivationMetadata{}, unavailableFailure("metadata_reference_unavailable")
	}
	source, err := readSource(ctx, a.state, target.SourceID)
	if err != nil {
		return ActivationMetadata{}, unavailableFailure("metadata_source_unavailable")
	}
	grant, err := readGrant(ctx, a.state, target.ReferenceID, target.RouteInstanceID, string(target.Mode))
	if err != nil {
		return ActivationMetadata{}, unavailableFailure("metadata_grant_unavailable")
	}
	if !source.Enabled || source.Ownership != OwnershipVendorObserver ||
		source.SourceID != target.SourceID || source.AccountID != target.AccountID ||
		ref.ReferenceID != target.ReferenceID || ref.AccountID != target.AccountID ||
		ref.SourceID != source.SourceID || !ref.Enabled ||
		source.Revision <= 0 || ref.Revision <= 0 || ref.ResolverRevision <= 0 {
		return ActivationMetadata{}, conflictFailure("metadata_identity_mismatch")
	}
	if grant.RouteInstanceID != target.RouteInstanceID || grant.RouteTypeID != target.RouteTypeID ||
		grant.Mode != target.Mode || grant.ExpectedCredentialClass != target.ExpectedCredentialClass ||
		grant.Revision <= 0 {
		return ActivationMetadata{}, wrongLaneFailure()
	}
	qualification, ok := a.qualification(target.ExpectedCredentialClass)
	if !ok {
		return ActivationMetadata{}, holdError(HoldChildMutationFence,
			"qualify the requested credential class before reading activation metadata",
			"credential class qualification is absent")
	}
	var generationValue *int64
	if ref.Generation != nil && *ref.Generation > 0 {
		value := *ref.Generation
		generationValue = &value
	}
	if !ReadAtUseSourceKind(source.Kind) && generationValue == nil {
		// Generations are in-process (state.go), so every launch loads each
		// reference as "registered" with none, as a standalone registration
		// leaves it. That reference has no fence to report yet: the
		// activation's own preparation observes the source and mints its first
		// generation (prepare_observe.go), and this read reports it from then
		// on. Any other state without a generation stays unavailable.
		if ref.State != "registered" {
			return ActivationMetadata{}, unavailableFailure("metadata_generation_unavailable")
		}
		if a.log != nil {
			a.log.Debug("activation metadata target awaits its first resolve", "module", "credential",
				"reference_id", target.ReferenceID, "route_instance_id", target.RouteInstanceID,
				"source_kind", source.Kind, "reference_state", ref.State)
		}
	} else if !ReadAtUseSourceKind(source.Kind) {
		generation, err := readGeneration(ctx, a.state, target.ReferenceID, *generationValue)
		if err != nil || generation == nil {
			return ActivationMetadata{}, unavailableFailure("metadata_generation_unavailable")
		}
		if generation.Generation <= 0 || generation.SourceID != source.SourceID || generation.SourceRevision != source.Revision || generation.ReferenceRevision != ref.Revision || generation.ResolverRevision != ref.ResolverRevision || generation.AuthClass != qualification.ExpectedAuthClass || generation.Outcome != string(seam.CredentialResolved) {
			return ActivationMetadata{}, conflictFailure("metadata_generation_mismatch")
		}
	}

	return ActivationMetadata{
		Target: ResolveTarget{
			ReferenceID: target.ReferenceID, SourceID: source.SourceID,
			AccountID: target.AccountID, RouteInstanceID: grant.RouteInstanceID,
			RouteTypeID: grant.RouteTypeID, Mode: grant.Mode,
			ExpectedCredentialClass: grant.ExpectedCredentialClass,
			ExpectedSourceRevision:  source.Revision, ExpectedReferenceRevision: ref.Revision,
			ExpectedGrantRevision: grant.Revision, ExpectedGeneration: generationValue,
		},
		ResolverRevision: ref.ResolverRevision, SourceKind: source.Kind,
	}, nil
}

func (a *Authority) qualification(class string) (CredentialQualification, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	qualification, ok := a.qualifications[class]
	return qualification, ok
}
