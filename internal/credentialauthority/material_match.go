package credentialauthority

import (
	"context"
	"crypto/subtle"
)

// maxMaterialScan bounds one duplicate scan. Each row is one enrolled pasted
// key, so the provider graph's own bounds keep this far smaller in practice.
const maxMaterialScan = 4096

// MaterialMatch is one stored source whose key equals the candidate. It names
// the source and its account only; the key never leaves this package.
type MaterialMatch struct {
	SourceID  string
	AccountID string
}

// MatchingAPIKeySources reports which stored sources for (provider, route)
// already hold exactly key. It exists so the same payer is never enrolled as
// two accounts by pasting one key twice. Rows that cannot be read are skipped
// and counted, never treated as a match; the caller decides whether an
// unreadable row matters. Every decrypted copy is wiped before return.
func (s *ProtectedMaterialStore) MatchingAPIKeySources(_ context.Context, providerID, routeTypeID string, key []byte) ([]MaterialMatch, int, error) {
	if s == nil || s.db == nil || providerID == "" || routeTypeID == "" || len(key) == 0 || len(key) > maxProtectedMaterial {
		return nil, 0, &MaterialEnrollmentError{Cause: "api_key_material_coordinates_invalid"}
	}
	stored, err := s.materialList(providerID, routeTypeID, maxMaterialScan)
	if err != nil {
		return nil, 0, &MaterialEnrollmentError{Cause: "api_key_material_settings_unreadable", err: err}
	}
	rows := stored
	matches := []MaterialMatch{}
	unreadable := 0
	for _, row := range rows {
		payload, _, err := unprotectProviderMaterial(row.Blob)
		zeroMaterial(row.Blob)
		if err != nil {
			unreadable++
			continue
		}
		prior, err := decodeMaterial(payload, row.SourceID, row.AccountID, providerID, routeTypeID)
		zeroMaterial(payload)
		if err != nil {
			unreadable++
			continue
		}
		if subtle.ConstantTimeCompare(prior, key) == 1 {
			matches = append(matches, MaterialMatch{SourceID: row.SourceID, AccountID: row.AccountID})
		}
		zeroMaterial(prior)
	}
	return matches, unreadable, nil
}
