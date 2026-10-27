package credentialauthority

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
)

// materialSection is the settings.json section that holds provider API-key
// material. A row is the platform-protected blob (or the unprotected payload,
// exactly as protectProviderMaterial returns it on this platform) plus the
// non-secret coordinates it was written for. This package owns the section.
const materialSection = "credential_material"

type materialRow struct {
	SourceID    string `json:"source_id"`
	AccountID   string `json:"account_id"`
	ProviderID  string `json:"provider_id"`
	RouteTypeID string `json:"route_type_id"`
	Blob        []byte `json:"blob"`
}

type materialDoc struct {
	Rows []materialRow `json:"rows"`
}

// materialMu serializes the read-modify-write of the whole section.
var materialMu sync.Mutex

var errMaterialMissing = errors.New("provider material row not found")

func (s *ProtectedMaterialStore) readDoc() (materialDoc, error) {
	var doc materialDoc
	if _, err := s.db.Homes().Settings.Read(materialSection, &doc); err != nil {
		return materialDoc{}, fmt.Errorf("read %s: %w", materialSection, err)
	}
	return doc, nil
}

// materialRead returns a copy of the row for sourceID.
func (s *ProtectedMaterialStore) materialRead(sourceID string) (materialRow, bool, error) {
	materialMu.Lock()
	defer materialMu.Unlock()
	doc, err := s.readDoc()
	if err != nil {
		return materialRow{}, false, err
	}
	for _, row := range doc.Rows {
		if row.SourceID == sourceID {
			row.Blob = append([]byte(nil), row.Blob...)
			return row, true, nil
		}
	}
	return materialRow{}, false, nil
}

// materialList returns copies of the rows for (provider, route), by source id.
func (s *ProtectedMaterialStore) materialList(providerID, routeTypeID string, limit int) ([]materialRow, error) {
	materialMu.Lock()
	defer materialMu.Unlock()
	doc, err := s.readDoc()
	if err != nil {
		return nil, err
	}
	var out []materialRow
	for _, row := range doc.Rows {
		if row.ProviderID == providerID && row.RouteTypeID == routeTypeID {
			row.Blob = append([]byte(nil), row.Blob...)
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SourceID < out[j].SourceID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// materialMutate applies fn to the section's rows and writes the result. fn
// returns the new row list; nothing is written when it errors.
func (s *ProtectedMaterialStore) materialMutate(op string, fn func(rows []materialRow) ([]materialRow, error)) error {
	materialMu.Lock()
	defer materialMu.Unlock()
	doc, err := s.readDoc()
	if err != nil {
		return err
	}
	rows, err := fn(doc.Rows)
	if err != nil {
		return err
	}
	if err := s.db.Homes().Settings.Write(materialSection, materialDoc{Rows: rows}); err != nil {
		return fmt.Errorf("write %s: %w", materialSection, err)
	}
	slog.Default().Debug("provider material section written", "module", "credential", "op", op, "rows", len(rows))
	return nil
}

func withoutSource(rows []materialRow, sourceID string) []materialRow {
	out := make([]materialRow, 0, len(rows))
	for _, row := range rows {
		if row.SourceID != sourceID {
			out = append(out, row)
		}
	}
	return out
}

// replaceBlobIf swaps sourceID's blob for payload only while it still equals
// old; it reports errLegacyMaterialChanged otherwise.
func replaceBlobIf(rows []materialRow, sourceID string, old, payload []byte) ([]materialRow, error) {
	for i := range rows {
		if rows[i].SourceID == sourceID {
			if !bytes.Equal(rows[i].Blob, old) {
				return nil, errLegacyMaterialChanged
			}
			rows[i].Blob = append([]byte(nil), payload...)
			return rows, nil
		}
	}
	return nil, errLegacyMaterialChanged
}
