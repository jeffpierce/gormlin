package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ProfileConfigSnapshot is the minimum read-only authority state needed to
// locate an adopted profile ledger. SnapshotJSON is returned only to the
// config owner; callers must not log it.
type ProfileConfigSnapshot struct {
	LedgerIdentity string
	SchemaVersion  int64
	Revision       uint64
	SnapshotJSON   []byte
}

// ReadProfileConfigSnapshot opens an existing candidate in SQLite read-only
// mode and reads its active config snapshot. recognized is true once the
// Gormlin application_id matches, even if later schema/config inspection fails.
// It never calls Open, migrates, changes journal mode, or exposes a DB handle.
func ReadProfileConfigSnapshot(ctx context.Context, path string) (snapshot ProfileConfigSnapshot, recognized bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := sql.Open(openSQLiteDriver, backupReadOnlyDSN(path))
	if err != nil {
		return snapshot, false, fmt.Errorf("ledger: open profile candidate read-only: %w", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return snapshot, false, fmt.Errorf("ledger: connect profile candidate read-only: %w", err)
	}
	var applicationID int64
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&applicationID); err != nil {
		return snapshot, false, fmt.Errorf("ledger: inspect profile candidate application id: %w", err)
	}
	if applicationID != int64(openApplicationID) {
		return snapshot, false, nil
	}
	recognized = true
	if err := db.QueryRowContext(ctx, `SELECT value FROM ledger_meta WHERE key=?`, openMetaKey).Scan(&snapshot.LedgerIdentity); err != nil {
		return snapshot, recognized, fmt.Errorf("ledger: profile candidate identity is unavailable: %w", err)
	}
	if !validUUID(snapshot.LedgerIdentity) {
		return snapshot, recognized, errors.New("ledger: profile candidate identity is malformed")
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&snapshot.SchemaVersion); err != nil {
		return snapshot, recognized, fmt.Errorf("ledger: inspect profile candidate schema version: %w", err)
	}
	var activeTable, revisionsTable string
	if err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='configuration_active'`).Scan(&activeTable); err != nil {
		return snapshot, recognized, fmt.Errorf("ledger: profile candidate configuration authority is unavailable: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='configuration_revisions'`).Scan(&revisionsTable); err != nil {
		return snapshot, recognized, fmt.Errorf("ledger: profile candidate configuration revisions are unavailable: %w", err)
	}
	var revision int64
	if err := db.QueryRowContext(ctx, `SELECT revision FROM configuration_active WHERE singleton=1`).Scan(&revision); err != nil {
		return snapshot, recognized, fmt.Errorf("ledger: profile candidate active revision is unavailable: %w", err)
	}
	if revision < 1 {
		return snapshot, recognized, errors.New("ledger: profile candidate active revision is invalid")
	}
	if err := db.QueryRowContext(ctx, `SELECT snapshot_json FROM configuration_revisions WHERE revision=?`, revision).Scan(&snapshot.SnapshotJSON); err != nil {
		return snapshot, recognized, fmt.Errorf("ledger: profile candidate active snapshot is unavailable: %w", err)
	}
	snapshot.Revision = uint64(revision)
	return snapshot, recognized, nil
}
