package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

type TranscriptMigrationReceipt struct {
	MigrationID          string `json:"migration_id"`
	LedgerIdentity       string `json:"ledger_identity"`
	BackupPath           string `json:"backup_path"`
	TranscriptRoot       string `json:"transcript_root"`
	BackupDigest         string `json:"backup_digest"`
	MessageCount         int64  `json:"message_count"`
	ResultCount          int64  `json:"result_count"`
	CorrespondenceDigest string `json:"correspondence_digest"`
	Complete             bool   `json:"complete"`
}

// MigrateCopiedProfileTranscripts copies committed SQL bodies into JSONL and
// records references without changing any legacy SQL body. The explicit copy
// permit is a marker written inside a disposable profile copy; its contents
// must equal the opened ledger identity.
func MigrateCopiedProfileTranscripts(ctx context.Context, store *Store, copiedProfileRoot, absRoot, backupPath, copyPermitPath string) (TranscriptMigrationReceipt, error) {
	if store == nil || store.ledger == nil {
		return TranscriptMigrationReceipt{}, errors.New("transcript migration requires an open copied-profile ledger")
	}
	for _, path := range []string{copiedProfileRoot, absRoot, backupPath, copyPermitPath} {
		if !filepath.IsAbs(path) {
			return TranscriptMigrationReceipt{}, errors.New("transcript migration paths must be absolute")
		}
	}
	for _, target := range []string{store.ledger.Path(), absRoot, backupPath, copyPermitPath} {
		if !pathWithin(copiedProfileRoot, target) {
			return TranscriptMigrationReceipt{}, errors.New("transcript migration target, files, backup, and permit must remain inside the explicit copied-profile root")
		}
	}
	permit, err := os.ReadFile(copyPermitPath)
	if err != nil || strings.TrimSpace(string(permit)) != store.ledger.Identity() {
		return TranscriptMigrationReceipt{}, errors.New("transcript migration requires a copied-profile permit matching the ledger identity")
	}
	return migrateProfileTranscriptsFromBackup(ctx, store, copiedProfileRoot, absRoot, backupPath)
}

// MigrateProfileTranscripts retains a consistent backup, writes JSONL bodies
// and references for the current profile, and leaves every legacy SQL body
// untouched as a rollback archive. The paths must remain inside profileRoot.
func MigrateProfileTranscripts(ctx context.Context, store *Store, profileRoot, absRoot, backupPath string) (TranscriptMigrationReceipt, error) {
	if store == nil || store.ledger == nil {
		return TranscriptMigrationReceipt{}, errors.New("transcript migration requires an open ledger")
	}
	for _, path := range []string{profileRoot, absRoot, backupPath} {
		if !filepath.IsAbs(path) {
			return TranscriptMigrationReceipt{}, errors.New("transcript migration paths must be absolute")
		}
	}
	for _, target := range []string{absRoot, backupPath} {
		if !pathWithin(profileRoot, target) {
			return TranscriptMigrationReceipt{}, errors.New("transcript files and retained backup must remain inside the explicit transcript profile root")
		}
	}
	return migrateProfileTranscriptsFromBackup(ctx, store, profileRoot, absRoot, backupPath)
}

func migrateProfileTranscriptsFromBackup(ctx context.Context, store *Store, profileRoot, absRoot, backupPath string) (TranscriptMigrationReceipt, error) {
	var receipt TranscriptMigrationReceipt
	profileRoot, absRoot, backupPath = filepath.Clean(profileRoot), filepath.Clean(absRoot), filepath.Clean(backupPath)
	if filepath.Clean(store.ledger.Path()) == filepath.Clean(backupPath) || filepath.Clean(absRoot) == filepath.Clean(backupPath) {
		return receipt, errors.New("transcript migration backup and transcript root must be separate from the ledger")
	}
	if err := requireTranscriptFileSchema(ctx, store.ledger); err != nil {
		return receipt, err
	}
	manifest, err := retainedTranscriptBackup(ctx, store.ledger, backupPath)
	if err != nil {
		return receipt, err
	}
	files, err := NewTranscriptFiles(absRoot)
	if err != nil {
		return receipt, err
	}
	snapshot, err := ledger.Open(ctx, backupPath, store.log)
	if err != nil {
		return receipt, fmt.Errorf("open retained transcript snapshot: %w", err)
	}
	defer snapshot.Close()
	if snapshot.Identity() != store.ledger.Identity() {
		return receipt, errors.New("retained transcript snapshot has another ledger identity")
	}
	receipt.LedgerIdentity, receipt.BackupPath, receipt.BackupDigest, receipt.TranscriptRoot = manifest.LedgerIdentity, backupPath, manifest.ContentDigest, filepath.Clean(absRoot)
	receipt.MigrationID = digestID(manifest.LedgerIdentity + "\x00" + manifest.ContentDigest + "\x00" + absRoot)
	if err := startTranscriptMigration(ctx, store.ledger, receipt); err != nil {
		return receipt, err
	}
	counts, correspondence, err := migrateTranscriptSnapshot(ctx, store.ledger, snapshot, files)
	if err != nil {
		return receipt, err
	}
	receipt.MessageCount, receipt.ResultCount, receipt.CorrespondenceDigest = counts[0], counts[1], correspondence
	if err := finishTranscriptMigration(ctx, store.ledger, receipt); err != nil {
		return receipt, err
	}
	receipt.Complete = true
	if err := registerTranscriptFiles(store.ledger, files); err != nil {
		return receipt, err
	}
	store.transcriptFiles = files
	return receipt, nil
}

func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func retainedTranscriptBackup(ctx context.Context, l *ledger.Ledger, path string) (ledger.BackupManifest, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		manifest, backupErr := l.Backup(ctx, path)
		if backupErr != nil {
			return manifest, fmt.Errorf("create consistent retained transcript backup: %w", backupErr)
		}
		return manifest, nil
	} else if err != nil {
		return ledger.BackupManifest{}, err
	}
	data, err := os.ReadFile(path + ".manifest.json")
	if err != nil {
		return ledger.BackupManifest{}, fmt.Errorf("read retained transcript backup manifest: %w", err)
	}
	var manifest ledger.BackupManifest
	if err := json.Unmarshal(data, &manifest); err != nil || manifest.LedgerIdentity != l.Identity() || manifest.ContentDigest == "" || manifest.IntegrityCheck != "ok" {
		return ledger.BackupManifest{}, errors.New("retained transcript backup manifest is invalid or belongs to another ledger")
	}
	fileDigest, err := hashTranscriptBackup(path)
	if err != nil || fileDigest != manifest.ContentDigest {
		return ledger.BackupManifest{}, errors.New("retained transcript backup digest does not match its manifest")
	}
	return manifest, nil
}

func hashTranscriptBackup(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func startTranscriptMigration(ctx context.Context, l *ledger.Ledger, receipt TranscriptMigrationReceipt) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var path, root, digest string
	err = tx.QueryRow(ctx, `SELECT source_backup_path,transcript_root,backup_digest FROM conversation_transcript_migrations WHERE migration_id=?`, receipt.MigrationID).Scan(&path, &root, &digest)
	if err == nil {
		if path != receipt.BackupPath || root != receipt.TranscriptRoot || digest != receipt.BackupDigest {
			return errors.New("transcript migration retry does not match its retained backup")
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_transcript_migrations(migration_id,ledger_identity,source_backup_path,transcript_root,backup_digest,started_at)
		VALUES(?,?,?,?,?,?)`, receipt.MigrationID, receipt.LedgerIdentity, receipt.BackupPath, receipt.TranscriptRoot, receipt.BackupDigest, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	return tx.Commit()
}

func finishTranscriptMigration(ctx context.Context, l *ledger.Ledger, receipt TranscriptMigrationReceipt) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `UPDATE conversation_transcript_migrations SET completed_at=?,message_count=?,result_count=?,correspondence_digest=? WHERE migration_id=? AND ledger_identity=? AND backup_digest=?`,
		time.Now().UTC().Format(time.RFC3339Nano), receipt.MessageCount, receipt.ResultCount, receipt.CorrespondenceDigest, receipt.MigrationID, receipt.LedgerIdentity, receipt.BackupDigest)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_transcript_file_authority(ledger_identity,transcript_root,initialized_at,source_kind,migration_id)
		VALUES(?,?,?,'copied-profile',?) ON CONFLICT(ledger_identity) DO UPDATE SET
		transcript_root=excluded.transcript_root,initialized_at=excluded.initialized_at,
		source_kind='copied-profile',migration_id=excluded.migration_id`,
		receipt.LedgerIdentity, receipt.TranscriptRoot, time.Now().UTC().Format(time.RFC3339Nano), receipt.MigrationID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
