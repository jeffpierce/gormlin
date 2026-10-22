package ledger

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
)

// RestoreRefusal names the verification check that stopped a restore before
// anything on disk changed.
type RestoreRefusal struct {
	Check  string
	Detail string
}

func (e *RestoreRefusal) Error() string {
	return fmt.Sprintf("ledger: restore refused (%s): %s", e.Check, e.Detail)
}

func refuseRestore(check, format string, args ...any) error {
	return &RestoreRefusal{Check: check, Detail: fmt.Sprintf(format, args...)}
}

type fileIdentity struct {
	backupIdentity
	Integrity string
}

// inspectLedgerFile opens path read-only (never through Open, which could
// change journal mode) and reads its identity; integrity is optional because
// it reads every page.
func inspectLedgerFile(ctx context.Context, path string, integrity bool) (fileIdentity, error) {
	var out fileIdentity
	if _, err := readHeaderApplicationID(path); err != nil {
		return out, err
	}
	db, err := sql.Open(openSQLiteDriver, backupReadOnlyDSN(path))
	if err != nil {
		return out, err
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		return out, err
	}
	out.backupIdentity, err = readBackupIdentity(ctx, db)
	if err != nil {
		return out, err
	}
	if integrity {
		if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&out.Integrity); err != nil {
			return out, fmt.Errorf("integrity_check: %w", err)
		}
		out.Integrity = strings.TrimSpace(out.Integrity)
	}
	return out, nil
}

// NewestRestorableBackup picks the newest backup in dir whose manifest reads
// and whose schema this binary can open. It does not verify the content; the
// restore itself does that before activation.
func NewestRestorableBackup(dir string, maxSchema int) (BackupEntry, error) {
	return NewestRestorableBackupWhere(dir, maxSchema, nil)
}

// NewestRestorableBackupWhere is NewestRestorableBackup with a caller check
// (for example the data-root guard) applied before a copy is chosen, so
// "latest" never picks a copy the restore would then refuse.
func NewestRestorableBackupWhere(dir string, maxSchema int, accept func(BackupEntry) error) (BackupEntry, error) {
	entries, err := ListBackups(dir)
	if err != nil {
		return BackupEntry{}, err
	}
	var skipped []string
	for _, entry := range entries {
		switch {
		case entry.Manifest == nil:
			skipped = append(skipped, entry.Name+": "+entry.ManifestErr)
		case maxSchema > 0 && entry.Manifest.SchemaVersion > maxSchema:
			skipped = append(skipped, fmt.Sprintf("%s: schema %d is newer than this build's %d", entry.Name, entry.Manifest.SchemaVersion, maxSchema))
		default:
			if accept != nil {
				if err := accept(entry); err != nil {
					skipped = append(skipped, entry.Name+": "+err.Error())
					continue
				}
			}
			return entry, nil
		}
	}
	if len(entries) == 0 {
		return BackupEntry{}, refuseRestore("no_backup", "no backups exist in %q", dir)
	}
	return BackupEntry{}, refuseRestore("no_restorable_backup", "no backup in %q can be restored by this build (%s)", dir, strings.Join(skipped, "; "))
}

// verifyRestoreSource checks the chosen file against its manifest, the
// Gormlin application id, SQLite integrity, and this build's schema bound.
func verifyRestoreSource(ctx context.Context, backupPath string, maxSchema int) (fileIdentity, BackupManifest, int64, string, error) {
	var manifest BackupManifest
	info, err := os.Stat(backupPath)
	if err != nil {
		return fileIdentity{}, manifest, 0, "", refuseRestore("backup_missing", "%v", err)
	}
	if !info.Mode().IsRegular() {
		return fileIdentity{}, manifest, 0, "", refuseRestore("backup_missing", "%q is not a regular file", backupPath)
	}
	manifest, manifestErr := readBackupManifest(backupPath + ".manifest.json")
	bytes, digest, err := hashBackup(backupPath)
	if err != nil {
		return fileIdentity{}, manifest, 0, "", refuseRestore("content_digest", "read backup: %v", err)
	}
	if manifestErr == nil && manifest.ContentDigest != digest {
		return fileIdentity{}, manifest, 0, "", refuseRestore("content_digest", "the backup changed after it was made (manifest %s, file %s)", short(manifest.ContentDigest), short(digest))
	}
	identity, err := inspectLedgerFile(ctx, backupPath, true)
	if err != nil {
		return identity, manifest, 0, "", refuseRestore("unreadable_backup", "%v", err)
	}
	if identity.ApplicationID != openApplicationID {
		return identity, manifest, 0, "", refuseRestore("application_id", "application_id=0x%08X is not a Gormlin ledger", identity.ApplicationID)
	}
	if !strings.EqualFold(identity.Integrity, "ok") {
		return identity, manifest, 0, "", refuseRestore("integrity_check", "SQLite reports %q", identity.Integrity)
	}
	if manifestErr == nil && (manifest.LedgerIdentity != identity.LedgerIdentity || manifest.SchemaVersion != identity.SchemaVersion) {
		return identity, manifest, 0, "", refuseRestore("manifest", "the file names ledger %s schema %d but its manifest says %s schema %d",
			identity.LedgerIdentity, identity.SchemaVersion, manifest.LedgerIdentity, manifest.SchemaVersion)
	}
	if maxSchema > 0 && identity.SchemaVersion > maxSchema {
		return identity, manifest, 0, "", refuseRestore("newer_schema", "the backup is at schema %d, newer than this build's %d; restore it with the build that made it", identity.SchemaVersion, maxSchema)
	}
	if manifestErr != nil {
		// A copy without a readable manifest (for example one the operator
		// made by hand from a quit app) is still verified above; the receipt
		// records that no manifest vouched for it.
		manifest = BackupManifest{}
	}
	return identity, manifest, bytes, digest, nil
}

func short(digest string) string {
	if len(digest) > 12 {
		return digest[:12]
	}
	return digest
}
