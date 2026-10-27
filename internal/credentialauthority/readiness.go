package credentialauthority

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReferenceReadiness is a value-only view of the current ledger resolution.
// It never reads a source locator or credential material.
type ReferenceReadiness struct {
	Exists            bool
	State             string
	CurrentGeneration *int64
}

func (a *Authority) ReadReferenceReadiness(ctx context.Context, operationID seam.OpaqueID, referenceID string) (ReferenceReadiness, error) {
	var out ReferenceReadiness
	if operationID == "" {
		operationID = seam.NewOpaqueID()
	}
	if a == nil || a.state == nil || referenceID == "" {
		return out, validationFailure("readiness_reference_identity_missing")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := a.open(); err != nil {
		a.logReadiness(operationID, referenceID, "failed", "credential_status_unavailable", "", nil)
		return out, err
	}
	ref, err := a.state.reference(referenceID)
	if err == errNotFound {
		a.logReadiness(operationID, referenceID, "missing", "credential_reference_missing", "", nil)
		return out, nil
	}
	out.State, out.CurrentGeneration = ref.State, ref.Generation
	out.Exists = true
	decision, cause := "missing", "credential_not_resolved"
	if out.State == "failed" {
		decision, cause = "failed", "credential_resolution_failed"
	} else if out.State == "resolved" && out.CurrentGeneration != nil && *out.CurrentGeneration > 0 {
		decision, cause = "resolved", "none"
	} else if out.State == "resolved" {
		decision, cause = "failed", "credential_generation_missing"
	}
	a.logReadiness(operationID, referenceID, decision, cause, out.State, out.CurrentGeneration)
	return out, nil
}

func (a *Authority) logReadiness(operationID seam.OpaqueID, referenceID, decision, cause, state string, generation *int64) {
	if a == nil || a.log == nil {
		return
	}
	var currentGeneration any = "not_resolved"
	if generation != nil {
		currentGeneration = *generation
	}
	a.log.Debug("credential reference readiness read", "module", string(seam.ModuleCredential),
		"operation_id", operationID, "credential_reference_id", safeLogID(referenceID),
		"reference_state", state, "current_generation", currentGeneration, "decision", decision, "cause", cause)
}
