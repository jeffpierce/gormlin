package credentialauthority

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

const maxProtectedMaterial = 128 * 1024

// LegacyMaterialError reports a closed reason that an earlier platform blob
// could not be recovered. It never carries the blob, key bytes or OS text.
type LegacyMaterialError struct{ Cause string }

func (e *LegacyMaterialError) Error() string {
	return "legacy provider material could not be recovered"
}

// ProtectedMaterialStore is the sole owner of provider API-key material. The
// ledger row contains only a DPAPI blob and non-secret coordinates.
type ProtectedMaterialStore struct{ db *ledger.Ledger }

func NewProtectedMaterialStore(db *ledger.Ledger) *ProtectedMaterialStore {
	return &ProtectedMaterialStore{db: db}
}

func (s *ProtectedMaterialStore) PutAPIKey(ctx context.Context, sourceID, accountID, providerID, routeTypeID string, key []byte) error {
	if s == nil || s.db == nil || sourceID == "" || accountID == "" || providerID == "" || routeTypeID == "" || len(key) == 0 || len(key) > maxProtectedMaterial {
		return errors.New("protected provider material coordinates are invalid")
	}
	payload, err := encodeMaterial(sourceID, accountID, providerID, routeTypeID, key)
	if err != nil {
		return err
	}
	defer zeroMaterial(payload)
	protected, err := protectProviderMaterial(payload)
	if err != nil {
		return err
	}
	defer zeroMaterial(protected)
	tx, err := s.db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var storedAccount, storedProvider, storedRoute string
	err = tx.QueryRow(ctx, `SELECT account_id,provider_id,route_type_id FROM credential_protected_material WHERE source_id=?`, sourceID).Scan(&storedAccount, &storedProvider, &storedRoute)
	if err == nil {
		if storedAccount != accountID || storedProvider != providerID || storedRoute != routeTypeID {
			return errors.New("provider material identity mismatch")
		}
		if _, err = tx.Exec(ctx, `UPDATE credential_protected_material SET protected_blob=?,revision=revision+1,updated_at=? WHERE source_id=?`, protected, now, sourceID); err != nil {
			return fmt.Errorf("provider material replace: %w", err)
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		if _, err = tx.Exec(ctx, `INSERT INTO credential_protected_material(source_id,account_id,provider_id,route_type_id,protected_blob,revision,created_at,updated_at) VALUES(?,?,?,?,?,1,?,?)`, sourceID, accountID, providerID, routeTypeID, protected, now, now); err != nil {
			return fmt.Errorf("provider material insert: %w", err)
		}
	} else {
		return fmt.Errorf("provider material lookup: %w", err)
	}
	return tx.Commit()
}

func (s *ProtectedMaterialStore) ReadAPIKey(ctx context.Context, sourceID, accountID, providerID, routeTypeID string) ([]byte, error) {
	return s.readAPIKey(ctx, sourceID, accountID, providerID, routeTypeID, 0)
}

func (s *ProtectedMaterialStore) readAPIKey(ctx context.Context, sourceID, accountID, providerID, routeTypeID string, retry int) ([]byte, error) {
	if s == nil || s.db == nil || sourceID == "" || accountID == "" || providerID == "" || routeTypeID == "" {
		return nil, errors.New("protected provider material coordinates are invalid")
	}
	tx, err := s.db.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	var storedAccount, storedProvider, storedRoute string
	var protected []byte
	err = tx.QueryRow(ctx, `SELECT account_id,provider_id,route_type_id,protected_blob FROM credential_protected_material WHERE source_id=?`, sourceID).Scan(&storedAccount, &storedProvider, &storedRoute, &protected)
	tx.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("protected provider material unavailable")
	}
	if err != nil || storedAccount != accountID || storedProvider != providerID || storedRoute != routeTypeID {
		return nil, errors.New("protected provider material identity mismatch")
	}
	payload, err := unprotectProviderMaterial(protected)
	if err != nil {
		zeroMaterial(protected)
		return nil, errors.New("protected provider material unavailable")
	}
	defer zeroMaterial(payload)
	key, err := decodeMaterial(payload, sourceID, accountID, providerID, routeTypeID)
	if err != nil {
		// Builds before the pre-polish material change stored this same payload
		// inside an OS-protected blob. Recover it once, without an unlock UI, and
		// replace only the blob we read so a concurrent key replacement wins.
		legacy, legacyErr := recoverLegacyProviderMaterial(protected)
		if legacyErr != nil {
			zeroMaterial(protected)
			return nil, &LegacyMaterialError{Cause: legacyMaterialCause(legacyErr)}
		}
		defer zeroMaterial(legacy)
		key, legacyErr = decodeMaterial(legacy, sourceID, accountID, providerID, routeTypeID)
		if legacyErr != nil {
			zeroMaterial(protected)
			return nil, &LegacyMaterialError{Cause: "legacy_blob_unauthentic"}
		}
		if replaceErr := s.replaceLegacyMaterial(ctx, sourceID, protected, legacy); replaceErr != nil {
			zeroMaterial(protected)
			zeroMaterial(key)
			if retry == 0 && errors.Is(replaceErr, errLegacyMaterialChanged) {
				return s.readAPIKey(ctx, sourceID, accountID, providerID, routeTypeID, 1)
			}
			return nil, replaceErr
		}
		slog.Default().Info("legacy provider material recovered", "module", "credential", "source_id", sourceID, "account_id", accountID, "platform", runtime.GOOS, "rewritten", true)
	}
	zeroMaterial(protected)
	return key, nil
}

var errLegacyMaterialChanged = errors.New("provider material changed during legacy recovery")

func legacyMaterialCause(err error) string {
	var legacy *LegacyMaterialError
	if errors.As(err, &legacy) && legacy != nil && legacy.Cause != "" {
		return legacy.Cause
	}
	return "legacy_material_unavailable"
}

func (s *ProtectedMaterialStore) replaceLegacyMaterial(ctx context.Context, sourceID string, oldBlob, payload []byte) error {
	tx, err := s.db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(ctx, `UPDATE credential_protected_material SET protected_blob=?,revision=revision+1,updated_at=? WHERE source_id=? AND protected_blob=?`,
		payload, time.Now().UTC().Format(time.RFC3339Nano), sourceID, oldBlob)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return errLegacyMaterialChanged
	}
	return tx.Commit()
}

func (s *ProtectedMaterialStore) DeleteAPIKey(ctx context.Context, sourceID string) error {
	if s == nil || s.db == nil || sourceID == "" {
		return errors.New("protected provider material coordinates are invalid")
	}
	tx, err := s.db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(ctx, `DELETE FROM credential_protected_material WHERE source_id=?`, sourceID); err != nil {
		return err
	}
	return tx.Commit()
}

func encodeMaterial(sourceID, accountID, providerID, routeTypeID string, key []byte) ([]byte, error) {
	parts := [][]byte{[]byte(sourceID), []byte(accountID), []byte(providerID), []byte(routeTypeID), key}
	size := 4
	for _, part := range parts {
		if len(part) > 65535 {
			return nil, errors.New("protected provider material field is too long")
		}
		size += 2 + len(part)
	}
	if size > maxProtectedMaterial {
		return nil, errors.New("protected provider material is too large")
	}
	out := make([]byte, size)
	copy(out, []byte("GORMAPI1"))
	offset := 4
	for _, part := range parts {
		binary.BigEndian.PutUint16(out[offset:offset+2], uint16(len(part)))
		offset += 2
		copy(out[offset:], part)
		offset += len(part)
	}
	return out, nil
}

func decodeMaterial(payload []byte, sourceID, accountID, providerID, routeTypeID string) ([]byte, error) {
	if len(payload) < 4 || string(payload[:4]) != "GORM" {
		return nil, errors.New("protected provider material is corrupt")
	}
	parts := make([][]byte, 5)
	offset := 4
	for i := range parts {
		if offset+2 > len(payload) {
			return nil, errors.New("protected provider material is corrupt")
		}
		n := int(binary.BigEndian.Uint16(payload[offset : offset+2]))
		offset += 2
		if n > len(payload)-offset {
			return nil, errors.New("protected provider material is corrupt")
		}
		parts[i] = append([]byte(nil), payload[offset:offset+n]...)
		offset += n
	}
	if offset != len(payload) || string(parts[0]) != sourceID || string(parts[1]) != accountID || string(parts[2]) != providerID || string(parts[3]) != routeTypeID || len(parts[4]) == 0 {
		return nil, errors.New("protected provider material identity mismatch")
	}
	key := append([]byte(nil), parts[4]...)
	for i := range parts {
		zeroMaterial(parts[i])
	}
	return key, nil
}
