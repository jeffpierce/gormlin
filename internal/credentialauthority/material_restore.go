package credentialauthority

import (
	"context"
	"errors"
)

// MaterialSnapshot is the exact stored row for one source before a key
// replacement: the already-protected blob and its coordinates, or the fact
// that no row existed. It never holds or exposes a plaintext key, and its
// printed forms are redacted.
type MaterialSnapshot struct {
	sourceID, accountID, providerID, routeTypeID string
	blob                                         []byte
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
		m.blob = nil
	}
}

// CaptureAPIKey records the source's stored row exactly as it is, so a key
// replacement whose activation fails can put it back byte for byte.
func (s *ProtectedMaterialStore) CaptureAPIKey(_ context.Context, sourceID string) (MaterialSnapshot, error) {
	if s == nil || s.db == nil || sourceID == "" {
		return MaterialSnapshot{}, errors.New("protected provider material coordinates are invalid")
	}
	out := MaterialSnapshot{sourceID: sourceID, captured: true}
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
	if s == nil || s.db == nil || !snapshot.captured || snapshot.sourceID == "" {
		return errors.New("protected provider material snapshot is invalid")
	}
	return s.materialMutate("restore", func(rows []materialRow) ([]materialRow, error) {
		rows = withoutSource(rows, snapshot.sourceID)
		if !snapshot.found {
			return rows, nil
		}
		return append(rows, materialRow{SourceID: snapshot.sourceID, AccountID: snapshot.accountID, ProviderID: snapshot.providerID, RouteTypeID: snapshot.routeTypeID, Blob: append([]byte(nil), snapshot.blob...)}), nil
	})
}
