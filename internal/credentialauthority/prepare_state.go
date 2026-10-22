package credentialauthority

import (
	"context"
	"database/sql"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type preparedObservationState struct {
	sourceBefore          SourceRecord
	sourceAfter           SourceRecord
	sourceBeforeExists    bool
	referenceBefore       storedReference
	referenceAfter        storedReference
	referenceBeforeExists bool
	grantBefore           storedGrant
	grantAfter            storedGrant
	grantBeforeExists     bool
	selected              *generationRow
	maxGeneration         int64
}

func (a *Authority) readActivationState(ctx context.Context, read interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, plan ActivationPlan) (preparedObservationState, error) {
	var err error
	sourceID := plan.Target.SourceID
	if sourceID == "" && plan.Register != nil {
		sourceID = plan.Register.SourceID
	}
	var referenceBefore storedReference
	var referenceErr error
	referenceBeforeExists := false
	if sourceID == "" && plan.Enroll == nil && plan.Replace == nil && plan.Register == nil {
		referenceBefore, referenceErr = readReference(ctx, read, plan.Target.ReferenceID)
		if referenceErr != nil {
			return preparedObservationState{}, prepareUnavailable("reference_unavailable")
		}
		referenceBeforeExists = true
		sourceID = referenceBefore.SourceID
	}
	if sourceID == "" {
		return preparedObservationState{}, prepareFailure(validationFailure("source_id_missing"), "invalid", "")
	}

	sourceBefore, sourceErr := readSource(ctx, read, sourceID)
	sourceBeforeExists := sourceErr == nil
	if sourceErr != nil && sourceErr != sql.ErrNoRows {
		return preparedObservationState{}, prepareUnavailable("source_lookup")
	}
	if sourceBeforeExists && plan.Target.ExpectedSourceRevision > 0 && sourceBefore.Revision != plan.Target.ExpectedSourceRevision {
		return preparedObservationState{}, prepareFailure(conflictFailure("expected_source_revision"), "conflict", "")
	}
	var sourceAfter SourceRecord
	switch {
	case plan.Enroll != nil:
		if sourceBeforeExists {
			return preparedObservationState{}, prepareFailure(conflictFailure("source_exists"), "conflict", "")
		}
		sourceAfter = SourceRecord{SourceID: plan.Enroll.SourceID, AccountID: plan.Enroll.AccountID, Kind: plan.Enroll.Kind, Ownership: plan.Enroll.Ownership, Revision: 1, Enabled: true, Locator: plan.Enroll.Locator}
	case plan.Replace != nil:
		if !sourceBeforeExists {
			return preparedObservationState{}, prepareUnavailable("source_unavailable")
		}
		sourceAfter = sourceBefore
		sourceAfter.Kind, sourceAfter.Ownership, sourceAfter.Locator = plan.Replace.Kind, plan.Replace.Ownership, plan.Replace.Locator
		sourceAfter.Revision, err = incrementRevision(sourceBefore.Revision)
		if err != nil {
			return preparedObservationState{}, err
		}
	default:
		if !sourceBeforeExists {
			return preparedObservationState{}, prepareUnavailable("source_unavailable")
		}
		sourceAfter = sourceBefore
	}
	if sourceAfter.SourceID != sourceID || sourceAfter.AccountID != plan.Target.AccountID {
		return preparedObservationState{}, prepareFailure(conflictFailure("source_account_mismatch"), "conflict", "")
	}
	if !sourceAfter.Enabled || sourceAfter.Ownership != OwnershipVendorObserver {
		return preparedObservationState{}, prepareHold(HoldChildMutationFence, HoldCauseCredentialHold, "delegated and managed source mutation remains held")
	}

	if !referenceBeforeExists {
		referenceBefore, referenceErr = readReference(ctx, read, plan.Target.ReferenceID)
		referenceBeforeExists = referenceErr == nil
	}
	if referenceErr != nil && referenceErr != sql.ErrNoRows {
		return preparedObservationState{}, prepareUnavailable("reference_lookup")
	}
	var referenceAfter storedReference
	var grantBefore, grantAfter storedGrant
	var grantBeforeExists bool
	resolverBase := int64(0)
	if referenceBeforeExists {
		resolverBase = referenceBefore.ResolverRevision
		if plan.Replace != nil {
			resolverBase, err = incrementRevision(resolverBase)
			if err != nil {
				return preparedObservationState{}, err
			}
		}
	}
	if plan.Register == nil {
		if !referenceBeforeExists {
			return preparedObservationState{}, prepareUnavailable("reference_unavailable")
		}
		referenceAfter = referenceBefore
		if plan.Replace != nil {
			referenceAfter.ResolverRevision = resolverBase
			referenceAfter.Generation = nil
			referenceAfter.State = "source_replaced"
		}
		grantBefore, grantBeforeExists = readTargetGrant(ctx, read, plan.Target.ReferenceID, plan.Target.RouteInstanceID, plan.Target.Mode)
		if !grantBeforeExists {
			return preparedObservationState{}, prepareFailure(wrongLaneFailure(), "missing_grant", "")
		}
		grantAfter = grantBefore
	} else {
		if sourceID != plan.Register.SourceID || plan.Register.ReferenceID != plan.Target.ReferenceID {
			return preparedObservationState{}, prepareFailure(conflictFailure("reference_plan_identity"), "conflict", "")
		}
		if !referenceBeforeExists {
			if plan.Register.ExpectedReferenceRevision != 0 {
				return preparedObservationState{}, prepareFailure(conflictFailure("reference_create_revision"), "conflict", "")
			}
			referenceAfter = storedReference{
				ReferenceID: plan.Register.ReferenceID, AccountID: plan.Register.AccountID, SourceID: plan.Register.SourceID,
				Enabled: plan.Register.Enabled, Revision: 1, ResolverRevision: 1, State: "registered",
			}
		} else {
			if plan.Register.ExpectedReferenceRevision != referenceBefore.Revision {
				return preparedObservationState{}, prepareFailure(conflictFailure("reference_revision"), "conflict", "")
			}
			referenceAfter = referenceBefore
			referenceAfter.Enabled = plan.Register.Enabled
			referenceAfter.Revision, err = incrementRevision(referenceBefore.Revision)
			if err != nil {
				return preparedObservationState{}, err
			}
			referenceAfter.ResolverRevision, err = incrementRevision(resolverBase)
			if err != nil {
				return preparedObservationState{}, err
			}
			referenceAfter.Generation = nil
			referenceAfter.State = "registered"
		}
		grantBefore, grantBeforeExists = readTargetGrant(ctx, read, plan.Target.ReferenceID, plan.Target.RouteInstanceID, plan.Target.Mode)
		grantAfter, err = plannedGrant(grantBefore, grantBeforeExists, plan.Register.Grants, plan.Target.RouteInstanceID, plan.Target.Mode)
		if err != nil {
			return preparedObservationState{}, err
		}
	}
	if referenceAfter.AccountID != plan.Target.AccountID || referenceAfter.SourceID != sourceID {
		return preparedObservationState{}, prepareFailure(conflictFailure("reference_identity"), "conflict", "")
	}
	if !referenceAfter.Enabled {
		return preparedObservationState{}, prepareUnavailable("reference_disabled")
	}
	if referenceAfter.Enabled != referenceBefore.Enabled && plan.Register == nil {
		return preparedObservationState{}, prepareFailure(conflictFailure("reference_enabled"), "conflict", "")
	}
	if grantAfter.RouteInstanceID != plan.Target.RouteInstanceID || grantAfter.RouteTypeID != plan.Target.RouteTypeID ||
		grantAfter.Mode != plan.Target.Mode || grantAfter.ExpectedCredentialClass != plan.Target.ExpectedCredentialClass {
		return preparedObservationState{}, prepareFailure(wrongLaneFailure(), "wrong_lane", "")
	}
	if plan.Target.ExpectedReferenceRevision > 0 && referenceBeforeExists && referenceBefore.Revision != plan.Target.ExpectedReferenceRevision {
		return preparedObservationState{}, prepareFailure(conflictFailure("expected_reference_revision"), "conflict", "")
	}
	if plan.Target.ExpectedReferenceRevision > 0 && !referenceBeforeExists {
		return preparedObservationState{}, prepareFailure(conflictFailure("expected_reference_revision"), "conflict", "")
	}
	if plan.Target.ExpectedGrantRevision > 0 && (!grantBeforeExists || grantBefore.Revision != plan.Target.ExpectedGrantRevision) && plan.Register == nil {
		return preparedObservationState{}, prepareFailure(conflictFailure("expected_grant_revision"), "conflict", "")
	}
	if plan.Target.ExpectedGeneration != nil && !ReadAtUseSourceKind(sourceAfter.Kind) {
		if referenceBefore.Generation == nil || *referenceBefore.Generation != *plan.Target.ExpectedGeneration {
			return preparedObservationState{}, prepareFailure(conflictFailure("expected_generation"), "conflict", "")
		}
	}

	var selected *generationRow
	if !ReadAtUseSourceKind(sourceAfter.Kind) && (plan.RequalifyCurrent || plan.Target.HistoricalGeneration != nil || (plan.Register == nil && plan.Replace == nil && plan.Enroll == nil && referenceBefore.Generation != nil)) {
		generation := plan.Target.HistoricalGeneration
		if plan.RequalifyCurrent {
			generation = plan.Target.ExpectedGeneration
		}
		if generation == nil {
			generation = referenceBefore.Generation
		}
		selected, err = readGeneration(ctx, read, plan.Target.ReferenceID, *generation)
		if err != nil {
			return preparedObservationState{}, prepareHold(HoldHistoricalGeneration, HoldCauseGenerationUnavailable, "the requested credential generation is unavailable")
		}
		if plan.Register != nil || plan.Replace != nil || plan.Enroll != nil {
			return preparedObservationState{}, prepareHold(HoldHistoricalGeneration, HoldCauseCredentialHold, "a historical generation cannot cross a source or reference mutation")
		}
		if selected.SourceRevision != sourceAfter.Revision || selected.ReferenceRevision != referenceAfter.Revision {
			return preparedObservationState{}, prepareHold(HoldHistoricalGeneration, HoldCauseCredentialHold, "the requested credential generation does not match the planned revisions")
		}
		// Ruling B: a trusted local credential file is re-read at each use, so an
		// expiry recorded at a previous launch says nothing about the token on disk
		// now and must not hold startup. See trusted_local_source.go.
		if !plan.RequalifyCurrent && !TrustedLocalSourceKind(sourceAfter.Kind) &&
			selected.ExpiresAt != nil && !selected.ExpiresAt.After(a.clock()) {
			return preparedObservationState{}, prepareUnavailable("historical_generation_expired")
		}
	}
	var maxGeneration int64
	if err := read.QueryRow(ctx, "SELECT COALESCE(MAX(generation),0) FROM credential_generations WHERE credential_reference_id=?", plan.Target.ReferenceID).Scan(&maxGeneration); err != nil {
		return preparedObservationState{}, prepareUnavailable("generation_lookup")
	}
	if maxGeneration < 0 || maxGeneration == 9223372036854775807 {
		return preparedObservationState{}, storageFailure("generation_overflow")
	}

	return preparedObservationState{sourceBefore: sourceBefore, sourceAfter: sourceAfter, sourceBeforeExists: sourceBeforeExists, referenceBefore: referenceBefore, referenceAfter: referenceAfter, referenceBeforeExists: referenceBeforeExists, grantBefore: grantBefore, grantAfter: grantAfter, grantBeforeExists: grantBeforeExists, selected: selected, maxGeneration: maxGeneration}, nil
}

func readTargetGrant(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, referenceID, route string, mode seam.ExecutionMode) (storedGrant, bool) {
	grant, err := readGrant(ctx, tx, referenceID, route, string(mode))
	return grant, err == nil
}

func plannedGrant(before storedGrant, exists bool, grants []Grant, route string, mode seam.ExecutionMode) (storedGrant, error) {
	for _, grant := range grants {
		if grant.RouteInstanceID != route || grant.Mode != mode {
			continue
		}
		revision := int64(1)
		if exists {
			revision, _ = incrementRevision(before.Revision)
		}
		return storedGrant{Grant: grant, Revision: revision}, nil
	}
	return storedGrant{}, prepareFailure(wrongLaneFailure(), "missing_grant", "")
}
