package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Contract §8 lines 281-286 define the outbox columns; lines 293-296 define
// the idempotency scope/key fence, result reference, and expiry.
var ledgerCoreMigrationSQL = []string{
	`CREATE TABLE ledger_outbox (outbox_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL, causal_ref TEXT NOT NULL, kind TEXT NOT NULL, payload_json TEXT, payload_digest TEXT, status TEXT NOT NULL CHECK(status IN ('pending', 'claimed', 'delivered', 'terminal-failed')), lease_owner TEXT, lease_expires_at TEXT, attempt_count INTEGER NOT NULL DEFAULT 0, last_error_json TEXT, far_side_receipt_ref TEXT, created_at TEXT NOT NULL, delivered_at TEXT)`,
	`CREATE TABLE ledger_idempotency (scope TEXT NOT NULL, key TEXT NOT NULL, result_ref TEXT, expires_at TEXT, created_at TEXT NOT NULL, PRIMARY KEY (scope, key))`,
}

func init() {
	Register(Migration{Version: 1, Name: "ledger-core", SQL: ledgerCoreMigrationSQL})
}

type Idempotency struct{}

func (Idempotency) Register(ctx context.Context, tx *WriteTx, scope, key string) (bool, error) {
	if tx == nil {
		return false, errors.New("ledger: idempotency register with nil transaction")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	result, err := tx.Exec(ctx,
		`INSERT OR IGNORE INTO ledger_idempotency (scope, key, created_at) VALUES (?, ?, ?)`,
		scope, key, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("ledger: read idempotency affected rows: %w", err)
	}
	return affected == 1, nil
}

type BackupManifest struct {
	ApplicationID    uint32    `json:"application_id"`
	LedgerIdentity   string    `json:"ledger_identity"`
	SchemaVersion    int       `json:"schema_version"`
	SourceGeneration int64     `json:"source_generation"`
	StartedAt        time.Time `json:"started_at"`
	FinishedAt       time.Time `json:"finished_at"`
	PageCount        int64     `json:"page_count"`
	ByteCount        int64     `json:"byte_count"`
	ContentDigest    string    `json:"content_digest"`
	IntegrityCheck   string    `json:"integrity_check"`
}

type BackupVerifyError struct {
	Path     string
	Check    string
	Expected string
	Observed string
	Err      error
}

func (e *BackupVerifyError) Error() string {
	detail := e.Check
	if e.Err != nil {
		detail += ": " + e.Err.Error()
	}
	return fmt.Sprintf("ledger: backup verification failed for %q: %s", e.Path, detail)
}
func (e *BackupVerifyError) Unwrap() error {
	return e.Err
}

var backupAfterVacuumIntoHook = func(string) error { return nil }

type backupIdentity struct {
	ApplicationID    uint32
	LedgerIdentity   string
	SchemaVersion    int
	SourceGeneration int64
	PageCount        int64
}

func (l *Ledger) Backup(ctx context.Context, dest string) (BackupManifest, error) {
	var empty BackupManifest
	if l == nil || l.db == nil {
		return empty, errors.New("ledger: backup with nil ledger")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(dest) == "" {
		return empty, errors.New("ledger: backup destination is empty")
	}
	destination, err := filepath.Abs(filepath.Clean(dest))
	if err != nil {
		return empty, fmt.Errorf("ledger: resolve backup destination: %w", err)
	}
	source, err := readBackupIdentity(ctx, l.db)
	if err != nil {
		return empty, fmt.Errorf("ledger: read source identity for backup: %w", err)
	}
	if source.ApplicationID != openApplicationID {
		return empty, fmt.Errorf("ledger: source application_id=0x%08X, want 0x%08X", source.ApplicationID, openApplicationID)
	}
	started := time.Now().UTC()
	tempFile, err := os.CreateTemp(filepath.Dir(destination), "."+filepath.Base(destination)+".tmp-*")
	if err != nil {
		return empty, fmt.Errorf("ledger: create backup temporary path: %w", err)
	}
	tempPath := tempFile.Name()
	if err := tempFile.Close(); err != nil {
		_ = os.Remove(tempPath)
		return empty, fmt.Errorf("ledger: close backup temporary path: %w", err)
	}
	defer func() {
		if tempPath != "" {
			_ = os.Remove(tempPath)
		}
	}()
	if _, err := l.db.ExecContext(ctx, "VACUUM INTO ?", tempPath); err != nil {
		return empty, fmt.Errorf("ledger: vacuum into backup: %w", err)
	}
	if backupAfterVacuumIntoHook != nil {
		if err := backupAfterVacuumIntoHook(tempPath); err != nil {
			return empty, fmt.Errorf("ledger: backup snapshot hook: %w", err)
		}
	}
	if err := os.Rename(tempPath, destination); err != nil {
		return empty, fmt.Errorf("ledger: publish backup %q: %w", destination, err)
	}
	tempPath = ""
	manifest, err := verifyBackupDestination(ctx, destination, source, started)
	if err != nil {
		if verifyErr, ok := err.(*BackupVerifyError); ok {
			if cleanupErr := os.Remove(destination); cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
				verifyErr.Err = errors.Join(verifyErr.Err, cleanupErr)
			}
		}
		return empty, err
	}
	manifestPath := destination + ".manifest.json"
	if err := writeBackupManifest(manifestPath, manifest); err != nil {
		_ = os.Remove(destination)
		_ = os.Remove(manifestPath)
		return empty, fmt.Errorf("ledger: write backup manifest: %w", err)
	}
	slog.Default().Info("ledger backup receipt", "module", "ledger", "receipt", true,
		"path", destination, "ledger_identity", manifest.LedgerIdentity,
		"schema_version", manifest.SchemaVersion, "source_generation", manifest.SourceGeneration,
		"page_count", manifest.PageCount, "byte_count", manifest.ByteCount,
		"content_digest", manifest.ContentDigest)
	return manifest, nil
}
func readBackupIdentity(ctx context.Context, q *sql.DB) (backupIdentity, error) {
	var result backupIdentity
	if err := q.QueryRowContext(ctx, "PRAGMA application_id").Scan(&result.ApplicationID); err != nil {
		return result, fmt.Errorf("read application_id: %w", err)
	}
	if err := q.QueryRowContext(ctx,
		"SELECT value FROM ledger_meta WHERE key = ?", openMetaKey).Scan(&result.LedgerIdentity); err != nil {
		return result, fmt.Errorf("read ledger_identity: %w", err)
	}
	if result.LedgerIdentity == "" {
		return result, errors.New("ledger_identity is empty")
	}
	userVersion, err := backupPragmaInt(ctx, q, "user_version")
	if err != nil {
		return result, fmt.Errorf("read user_version: %w", err)
	}
	result.SchemaVersion = int(userVersion)
	result.SourceGeneration, err = backupPragmaInt(ctx, q, "data_version")
	if err != nil {
		return result, fmt.Errorf("read data_version: %w", err)
	}
	return result, nil
}
func backupPragmaInt(ctx context.Context, q *sql.DB, name string) (int64, error) {
	var value int64
	if err := q.QueryRowContext(ctx, "PRAGMA "+name).Scan(&value); err != nil {
		return 0, err
	}
	return value, nil
}
func verifyBackupDestination(ctx context.Context, path string, source backupIdentity, started time.Time) (BackupManifest, error) {
	var empty BackupManifest
	db, err := sql.Open(openSQLiteDriver, backupReadOnlyDSN(path))
	if err != nil {
		return empty, newBackupVerifyError(path, "open", err)
	}
	fail := func(check string, cause error, values ...string) (BackupManifest, error) {
		_ = db.Close()
		return empty, newBackupVerifyError(path, check, cause, values...)
	}
	if err := db.PingContext(ctx); err != nil {
		return fail("open", err)
	}
	destination, err := readBackupIdentity(ctx, db)
	if err != nil {
		return fail("identity readback", err)
	}
	if destination.ApplicationID != source.ApplicationID {
		return fail("application_id", fmt.Errorf("source and destination differ"),
			fmt.Sprintf("0x%08X", source.ApplicationID), fmt.Sprintf("0x%08X", destination.ApplicationID))
	}
	if destination.LedgerIdentity != source.LedgerIdentity {
		return fail("ledger_identity", fmt.Errorf("source and destination differ"), source.LedgerIdentity, destination.LedgerIdentity)
	}
	if destination.SchemaVersion != source.SchemaVersion {
		return fail("user_version", fmt.Errorf("source and destination differ"), fmt.Sprint(source.SchemaVersion), fmt.Sprint(destination.SchemaVersion))
	}
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
		return fail("integrity_check", err)
	}
	integrity = strings.TrimSpace(integrity)
	if !strings.EqualFold(integrity, "ok") {
		return fail("integrity_check", fmt.Errorf("integrity check was not ok"), "ok", integrity)
	}
	destination.PageCount, err = backupPragmaInt(ctx, db, "page_count")
	if err != nil {
		return fail("page_count", err)
	}
	if err := db.Close(); err != nil {
		return empty, newBackupVerifyError(path, "close", err)
	}
	byteCount, digest, err := hashBackup(path)
	if err != nil {
		return empty, newBackupVerifyError(path, "content digest", err)
	}
	return BackupManifest{
		ApplicationID:    destination.ApplicationID,
		LedgerIdentity:   destination.LedgerIdentity,
		SchemaVersion:    destination.SchemaVersion,
		SourceGeneration: destination.SourceGeneration,
		StartedAt:        started,
		FinishedAt:       time.Now().UTC(),
		PageCount:        destination.PageCount,
		ByteCount:        byteCount,
		ContentDigest:    digest,
		IntegrityCheck:   integrity,
	}, nil
}
func newBackupVerifyError(path, check string, err error, values ...string) *BackupVerifyError {
	result := &BackupVerifyError{Path: path, Check: check, Err: err}
	if len(values) == 2 {
		result.Expected, result.Observed = values[0], values[1]
	}
	return result
}
func backupReadOnlyDSN(path string) string {
	path = filepath.ToSlash(path)
	path = strings.ReplaceAll(path, "%", "%25")
	path = strings.ReplaceAll(path, "?", "%3F")
	path = strings.ReplaceAll(path, "#", "%23")
	return "file:" + path + "?mode=ro"
}
func hashBackup(path string) (int64, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer file.Close()
	hash := sha256.New()
	count, err := io.Copy(hash, file)
	if err != nil {
		return 0, "", err
	}
	return count, hex.EncodeToString(hash.Sum(nil)), nil
}
func writeBackupManifest(path string, manifest BackupManifest) error {
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}
