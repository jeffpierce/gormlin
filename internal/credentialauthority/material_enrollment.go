package credentialauthority

import (
	"context"
	"crypto/subtle"
	"errors"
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
func (s *ProtectedMaterialStore) PutAPIKeyForEnrollment(_ context.Context, sourceID, accountID, providerID, routeTypeID string, key []byte) error {
	if s == nil || s.db == nil || sourceID == "" || accountID == "" || providerID == "" || routeTypeID == "" || len(key) == 0 || len(key) > maxProtectedMaterial {
		return &MaterialEnrollmentError{Cause: "api_key_material_coordinates_invalid"}
	}
	row, found, err := s.materialRead(sourceID)
	if err != nil {
		return &MaterialEnrollmentError{Cause: "api_key_material_settings_unreadable", err: err}
	}
	if found {
		defer zeroMaterial(row.Blob)
		if row.AccountID != accountID || row.ProviderID != providerID || row.RouteTypeID != routeTypeID {
			return &MaterialEnrollmentError{Cause: "api_key_material_identity_mismatch"}
		}
		payload, _, readErr := unprotectProviderMaterial(row.Blob)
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
	payload, err := encodeMaterial(sourceID, accountID, providerID, routeTypeID, key)
	if err != nil {
		return &MaterialEnrollmentError{Cause: "api_key_material_encoding_failed", err: err}
	}
	defer zeroMaterial(payload)
	protected, _, err := protectProviderMaterial(sourceID, payload)
	if err != nil {
		return &MaterialEnrollmentError{Cause: "api_key_material_protection_failed", err: err}
	}
	defer zeroMaterial(protected)
	err = s.materialMutate("enroll", func(rows []materialRow) ([]materialRow, error) {
		for _, existing := range rows {
			if existing.SourceID == sourceID {
				return nil, errors.New("provider material appeared during enrollment")
			}
		}
		return append(rows, materialRow{SourceID: sourceID, AccountID: accountID, ProviderID: providerID, RouteTypeID: routeTypeID, Blob: append([]byte(nil), protected...)}), nil
	})
	if err != nil {
		releaseReplaced(sourceID, protected)
		return &MaterialEnrollmentError{Cause: "api_key_material_settings_write_failed", err: err}
	}
	return nil
}
