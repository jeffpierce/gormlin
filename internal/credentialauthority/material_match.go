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
func (s *ProtectedMaterialStore) MatchingAPIKeySources(ctx context.Context, providerID, routeTypeID string, key []byte) ([]MaterialMatch, int, error) {
	if s == nil || s.db == nil || providerID == "" || routeTypeID == "" || len(key) == 0 || len(key) > maxProtectedMaterial {
		return nil, 0, &MaterialEnrollmentError{Cause: "api_key_material_coordinates_invalid"}
	}
	read, err := s.db.BeginRead(ctx)
	if err != nil {
		return nil, 0, &MaterialEnrollmentError{Cause: "api_key_material_storage_unavailable", err: err}
	}
	type stored struct {
		sourceID, accountID string
		blob                []byte
	}
	var rows []stored
	query, err := read.Query(ctx, `SELECT source_id,account_id,protected_blob FROM credential_protected_material WHERE provider_id=? AND route_type_id=? ORDER BY source_id LIMIT ?`, providerID, routeTypeID, maxMaterialScan)
	if err != nil {
		read.Close()
		return nil, 0, &MaterialEnrollmentError{Cause: "api_key_material_storage_unavailable", err: err}
	}
	for query.Next() {
		var row stored
		if err := query.Scan(&row.sourceID, &row.accountID, &row.blob); err != nil {
			query.Close()
			read.Close()
			return nil, 0, &MaterialEnrollmentError{Cause: "api_key_material_storage_unavailable", err: err}
		}
		rows = append(rows, row)
	}
	scanErr := query.Err()
	query.Close()
	read.Close()
	if scanErr != nil {
		for _, row := range rows {
			zeroMaterial(row.blob)
		}
		return nil, 0, &MaterialEnrollmentError{Cause: "api_key_material_storage_unavailable", err: scanErr}
	}
	matches := []MaterialMatch{}
	unreadable := 0
	for _, row := range rows {
		payload, err := unprotectProviderMaterial(row.blob)
		zeroMaterial(row.blob)
		if err != nil {
			unreadable++
			continue
		}
		prior, err := decodeMaterial(payload, row.sourceID, row.accountID, providerID, routeTypeID)
		zeroMaterial(payload)
		if err != nil {
			unreadable++
			continue
		}
		if subtle.ConstantTimeCompare(prior, key) == 1 {
			matches = append(matches, MaterialMatch{SourceID: row.sourceID, AccountID: row.accountID})
		}
		zeroMaterial(prior)
	}
	return matches, unreadable, nil
}
