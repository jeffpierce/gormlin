package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// BackupExistingReadOnly makes a verified, coherent snapshot from an existing
// ledger without passing the source through Open (which can change journal
// mode). A read-only SQLite connection sees a live WAL snapshot; SQLite may
// update ephemeral shared-memory coordination bytes while opening that WAL.
func BackupExistingReadOnly(ctx context.Context, sourcePath, destPath string) (BackupManifest, error) {
	var empty BackupManifest
	if ctx == nil {
		ctx = context.Background()
	}
	source, err := filepath.Abs(filepath.Clean(sourcePath))
	if err != nil {
		return empty, fmt.Errorf("ledger: resolve existing source: %w", err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return empty, fmt.Errorf("ledger: inspect existing source: %w", err)
	}
	if !info.Mode().IsRegular() {
		return empty, errors.New("ledger: existing source is not a regular file")
	}
	if destPath == "" {
		return empty, errors.New("ledger: existing backup destination is empty")
	}
	destination, err := filepath.Abs(filepath.Clean(destPath))
	if err != nil {
		return empty, fmt.Errorf("ledger: resolve existing backup destination: %w", err)
	}
	if sameBackupPath(source, destination) {
		return empty, errors.New("ledger: existing backup destination equals its source")
	}
	if _, err := os.Lstat(destination); err == nil {
		return empty, errors.New("ledger: existing backup destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return empty, fmt.Errorf("ledger: inspect existing backup destination: %w", err)
	}
	db, err := sql.Open(openSQLiteDriver, backupReadOnlyDSN(source))
	if err != nil {
		return empty, fmt.Errorf("ledger: open existing source read-only: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return empty, fmt.Errorf("ledger: connect to existing source read-only: %w", err)
	}
	identity, err := readBackupIdentity(ctx, db)
	if err != nil {
		_ = db.Close()
		return empty, fmt.Errorf("ledger: read existing source metadata: %w", err)
	}
	if identity.ApplicationID != openApplicationID {
		_ = db.Close()
		return empty, fmt.Errorf("ledger: existing source application_id=0x%08X, want 0x%08X", identity.ApplicationID, openApplicationID)
	}
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
		_ = db.Close()
		return empty, fmt.Errorf("ledger: check existing source integrity: %w", err)
	}
	if integrity != "ok" {
		_ = db.Close()
		return empty, errors.New("ledger: existing source integrity check failed")
	}
	manifest, backupErr := (&Ledger{db: db}).Backup(ctx, destination)
	closeErr := db.Close()
	if backupErr != nil || closeErr != nil {
		return empty, errors.Join(backupErr, closeErr)
	}
	return manifest, nil
}

func sameBackupPath(a, b string) bool {
	if filepath.VolumeName(a) != filepath.VolumeName(b) {
		return false
	}
	if os.PathSeparator == '\\' {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
