package credentialauthority

import (
	"context"
	"database/sql"
	"errors"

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
	if a == nil || a.ledger == nil || referenceID == "" {
		return out, validationFailure("readiness_reference_identity_missing")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	read, err := a.beginRead(ctx)
	if err != nil {
		a.logReadiness(operationID, referenceID, "failed", "credential_status_unavailable", "", nil)
		return out, err
	}
	defer read.Close()
	var generation sql.NullInt64
	err = read.QueryRow(ctx, `SELECT state,current_generation FROM credential_references WHERE credential_reference_id=?`, referenceID).Scan(&out.State, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		a.logReadiness(operationID, referenceID, "missing", "credential_reference_missing", "", nil)
		return out, nil
	}
	if err != nil {
		a.logReadiness(operationID, referenceID, "failed", "credential_status_read_failed", "", nil)
		return out, storageFailure("readiness_reference_read_failed")
	}
	out.Exists = true
	if generation.Valid {
		value := generation.Int64
		out.CurrentGeneration = &value
	}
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
