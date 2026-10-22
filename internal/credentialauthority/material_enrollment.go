package credentialauthority

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"time"
)

type MaterialEnrollmentError struct {
	Cause string
	err   error
}

func (e *MaterialEnrollmentError) Unwrap() error { return e.err }

func (e *MaterialEnrollmentError) Error() string {
	return "protected provider material enrollment failed (" + e.Cause + ")"
}

// PutAPIKeyForEnrollment inserts one exact selected source. Reentry never
// replaces a later explicit material update or advances its revision.
// Ordinary PutAPIKey remains the separate explicit replacement operation.
func (s *ProtectedMaterialStore) PutAPIKeyForEnrollment(ctx context.Context, sourceID, accountID, providerID, routeTypeID string, key []byte) error {
	if s == nil || s.db == nil || sourceID == "" || accountID == "" || providerID == "" || routeTypeID == "" || len(key) == 0 || len(key) > maxProtectedMaterial {
		return &MaterialEnrollmentError{Cause: "api_key_material_coordinates_invalid"}
	}
	tx, err := s.db.BeginWrite(ctx)
	if err != nil {
		return &MaterialEnrollmentError{Cause: "api_key_material_storage_unavailable", err: err}
	}
	defer tx.Rollback()
	var account, provider, route string
	var blob []byte
	err = tx.QueryRow(ctx, `SELECT account_id,provider_id,route_type_id,protected_blob FROM credential_protected_material WHERE source_id=?`, sourceID).Scan(&account, &provider, &route, &blob)
	if err == nil {
		defer zeroMaterial(blob)
		if account != accountID || provider != providerID || route != routeTypeID {
			return &MaterialEnrollmentError{Cause: "api_key_material_identity_mismatch"}
		}
		payload, readErr := unprotectProviderMaterial(blob)
		if readErr != nil {
			return &MaterialEnrollmentError{Cause: "api_key_material_unreadable", err: readErr}
		}
		defer zeroMaterial(payload)
		prior, readErr := decodeMaterial(payload, sourceID, accountID, providerID, routeTypeID)
		if readErr != nil {
			return &MaterialEnrollmentError{Cause: "api_key_material_unreadable", err: readErr}
		}
		defer zeroMaterial(prior)
		if subtle.ConstantTimeCompare(prior, key) != 1 {
			return &MaterialEnrollmentError{Cause: "api_key_material_changed"}
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return &MaterialEnrollmentError{Cause: "api_key_material_storage_unavailable", err: err}
	}
	payload, err := encodeMaterial(sourceID, accountID, providerID, routeTypeID, key)
	if err != nil {
		return &MaterialEnrollmentError{Cause: "api_key_material_encoding_failed", err: err}
	}
	defer zeroMaterial(payload)
	protected, err := protectProviderMaterial(payload)
	if err != nil {
		return &MaterialEnrollmentError{Cause: "api_key_material_protection_failed", err: err}
	}
	defer zeroMaterial(protected)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO credential_protected_material(source_id,account_id,provider_id,route_type_id,protected_blob,revision,created_at,updated_at) VALUES(?,?,?,?,?,1,?,?)`, sourceID, accountID, providerID, routeTypeID, protected, now, now)
	if err != nil {
		return &MaterialEnrollmentError{Cause: "api_key_material_insert_failed", err: err}
	}
	if err = tx.Commit(); err != nil {
		return &MaterialEnrollmentError{Cause: "api_key_material_commit_unknown", err: err}
	}
	return nil
}
