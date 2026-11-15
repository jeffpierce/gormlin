package credentialauthority

import (
	"bytes"
	"context"
	"errors"
)

// MaterialSnapshot is the exact stored row for one source before a key
// replacement: the already-protected blob and its coordinates, or the fact
// that no row existed. If platform protection was unavailable the captured
// payload may be plaintext; all printed forms are always redacted.
type MaterialSnapshot struct {
	sourceID, accountID, providerID, routeTypeID string
	blob                                         []byte
	candidate                                    []byte
	owner                                        *ProtectedMaterialStore
	found                                        bool
	captured                                     bool
}

func (MaterialSnapshot) String() string   { return "credentialauthority.MaterialSnapshot{redacted}" }
func (MaterialSnapshot) GoString() string { return "credentialauthority.MaterialSnapshot{redacted}" }

// Existed reports whether the source had stored material when captured.
func (m MaterialSnapshot) Existed() bool { return m.found }

// Wipe zeroes the captured protected blob.
func (m *MaterialSnapshot) Wipe() {
	if m != nil {
		zeroMaterial(m.blob)
		zeroMaterial(m.candidate)
		m.candidate = nil
		m.blob = nil
		m.captured = false
		m.owner = nil
	}
}

// CaptureAPIKey records the source's stored row exactly as it is, so a key
// replacement whose activation fails can put it back byte for byte.
func (s *ProtectedMaterialStore) CaptureAPIKey(_ context.Context, sourceID string) (MaterialSnapshot, error) {
	if s == nil || s.db == nil || sourceID == "" {
		return MaterialSnapshot{}, errors.New("protected provider material coordinates are invalid")
	}
	out := MaterialSnapshot{sourceID: sourceID, captured: true, owner: s}
	row, found, err := s.materialRead(sourceID)
	if err != nil {
		return MaterialSnapshot{}, err
	}
	if !found {
		return out, nil
	}
	out.accountID, out.providerID, out.routeTypeID, out.blob, out.found = row.AccountID, row.ProviderID, row.RouteTypeID, row.Blob, true
	return out, nil
}

// RestoreAPIKey puts a captured row back: the exact blob when one existed, or
// no row at all when none did (a conversion from an environment key).
func (s *ProtectedMaterialStore) RestoreAPIKey(_ context.Context, snapshot MaterialSnapshot) error {
	if s == nil || s.db == nil || !snapshot.captured || snapshot.sourceID == "" || snapshot.owner != s {
		return errors.New("protected provider material snapshot is invalid")
	}
	return s.materialMutate("restore", func(rows []materialRow) ([]materialRow, error) {
		if len(snapshot.candidate) > 0 {
			matched := false
			for _, row := range rows {
				if row.SourceID == snapshot.sourceID && bytes.Equal(row.Blob, snapshot.candidate) {
					matched = true
				}
			}
			if !matched {
				return nil, errors.New("provider material changed before rollback")
			}
		}
		rows = withoutSource(rows, snapshot.sourceID)
		if !snapshot.found {
			return rows, nil
		}
		return append(rows, materialRow{SourceID: snapshot.sourceID, AccountID: snapshot.accountID, ProviderID: snapshot.providerID, RouteTypeID: snapshot.routeTypeID, Blob: append([]byte(nil), snapshot.blob...)}), nil
	})
}

// PutAPIKeyForActivation compares the captured row before installing a distinct
// immutable version. The previous keychain item remains usable for rollback.
func (s *ProtectedMaterialStore) PutAPIKeyForActivation(ctx context.Context, snapshot *MaterialSnapshot, accountID, providerID, routeTypeID string, key []byte) error {
	if snapshot == nil || snapshot.owner != s || !snapshot.captured {
		return errors.New("provider material snapshot owner mismatch")
	}
	return s.putAPIKey(ctx, snapshot.sourceID, accountID, providerID, routeTypeID, key, snapshot)
}

func (m MaterialSnapshot) matches(rows []materialRow) bool {
	for _, row := range rows {
		if row.SourceID == m.sourceID {
			return m.found && row.AccountID == m.accountID && row.ProviderID == m.providerID && row.RouteTypeID == m.routeTypeID && bytes.Equal(row.Blob, m.blob)
		}
	}
	return !m.found
}
