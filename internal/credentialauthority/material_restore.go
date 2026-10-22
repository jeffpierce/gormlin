package credentialauthority

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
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
func (s *ProtectedMaterialStore) CaptureAPIKey(ctx context.Context, sourceID string) (MaterialSnapshot, error) {
	if s == nil || s.db == nil || sourceID == "" {
		return MaterialSnapshot{}, errors.New("protected provider material coordinates are invalid")
	}
	read, err := s.db.BeginRead(ctx)
	if err != nil {
		return MaterialSnapshot{}, err
	}
	defer read.Close()
	out := MaterialSnapshot{sourceID: sourceID, captured: true}
	err = read.QueryRow(ctx, `SELECT account_id,provider_id,route_type_id,protected_blob FROM credential_protected_material WHERE source_id=?`, sourceID).
		Scan(&out.accountID, &out.providerID, &out.routeTypeID, &out.blob)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return MaterialSnapshot{}, fmt.Errorf("provider material capture: %w", err)
	}
	out.found = true
	return out, nil
}

// RestoreAPIKey puts a captured row back: the exact blob when one existed, or
// no row at all when none did (a conversion from an environment key).
func (s *ProtectedMaterialStore) RestoreAPIKey(ctx context.Context, snapshot MaterialSnapshot) error {
	if s == nil || s.db == nil || !snapshot.captured || snapshot.sourceID == "" {
		return errors.New("protected provider material snapshot is invalid")
	}
	tx, err := s.db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !snapshot.found {
		if _, err := tx.Exec(ctx, `DELETE FROM credential_protected_material WHERE source_id=?`, snapshot.sourceID); err != nil {
			return fmt.Errorf("provider material restore delete: %w", err)
		}
		return tx.Commit()
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.Exec(ctx, `UPDATE credential_protected_material SET protected_blob=?,revision=revision+1,updated_at=? WHERE source_id=? AND account_id=? AND provider_id=? AND route_type_id=?`,
		snapshot.blob, now, snapshot.sourceID, snapshot.accountID, snapshot.providerID, snapshot.routeTypeID)
	if err != nil {
		return fmt.Errorf("provider material restore: %w", err)
	}
	if changed, err := result.RowsAffected(); err != nil || changed != 1 {
		if _, err := tx.Exec(ctx, `INSERT INTO credential_protected_material(source_id,account_id,provider_id,route_type_id,protected_blob,revision,created_at,updated_at) VALUES(?,?,?,?,?,1,?,?)`,
			snapshot.sourceID, snapshot.accountID, snapshot.providerID, snapshot.routeTypeID, snapshot.blob, now, now); err != nil {
			return fmt.Errorf("provider material restore insert: %w", err)
		}
	}
	return tx.Commit()
}
