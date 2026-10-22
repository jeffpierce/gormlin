package ledger

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// PreMigrationBackupError is the refusal to upgrade an existing ledger whose
// safety copy could not be made. Nothing was applied, so the previous build
// can still open the file.
type PreMigrationBackupError struct {
	From, Target int
	Dir          string
	Err          error
}

func (e *PreMigrationBackupError) Error() string {
	return fmt.Sprintf("ledger: did not upgrade the schema from version %d to %d because the safety copy could not be made in %q (%v); nothing was changed and the previous Gormlin build can still open this ledger",
		e.From, e.Target, e.Dir, e.Err)
}

func (e *PreMigrationBackupError) Unwrap() error { return e.Err }

// MigrationBackup is the verified copy taken before a schema upgrade.
type MigrationBackup struct {
	Path     string
	Manifest BackupManifest
	Duration time.Duration
	Pruned   []string
}

// BackupBeforeMigration takes a verified VACUUM INTO copy of the ledger in
// its backup folder before any pending step runs, then applies retention to
// earlier pre-migration copies. It must run before Migrate, while the open
// connection is the only user of the file.
func (l *Ledger) BackupBeforeMigration(ctx context.Context, plan MigrationPlan, keep int, log *slog.Logger) (MigrationBackup, error) {
	var out MigrationBackup
	if log == nil {
		log = slog.Default()
	}
	if l == nil || l.db == nil {
		return out, errors.New("ledger: pre-migration backup on nil ledger")
	}
	dir := BackupDir(l.path)
	fail := func(err error) (MigrationBackup, error) {
		log.Warn("ledger pre-migration backup failed", "module", "ledger", "receipt", true,
			"from", plan.From, "target", plan.Target, "dir", dir, "error_type", fmt.Sprintf("%T", err), "cause", err.Error())
		return out, &PreMigrationBackupError{From: plan.From, Target: plan.Target, Dir: dir, Err: err}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail(fmt.Errorf("create backup folder: %w", err))
	}
	if err := l.requireBackupSpace(ctx, dir, log); err != nil {
		return fail(err)
	}
	started := time.Now()
	out.Path = filepath.Join(dir, PreMigrationBackupName(plan.From, plan.Target, started))
	log.Info("ledger pre-migration backup started", "module", "ledger", "receipt", true, "from", plan.From, "target", plan.Target,
		"pending", len(plan.Pending), "path", out.Path)
	manifest, err := l.Backup(ctx, out.Path)
	if err != nil {
		return fail(err)
	}
	out.Manifest, out.Duration = manifest, time.Since(started)
	log.Info("ledger pre-migration backup receipt", "module", "ledger", "receipt", true,
		"from", plan.From, "target", plan.Target, "path", out.Path, "bytes", manifest.ByteCount,
		"ledger_identity", manifest.LedgerIdentity, "schema_version", manifest.SchemaVersion,
		"content_digest", manifest.ContentDigest, "duration_ms", out.Duration.Milliseconds())
	pruned, pruneErr := PruneBackups(dir, PreMigrationBackupPrefix, keep, log)
	out.Pruned = pruned
	if pruneErr != nil {
		// Retention is housekeeping: the new verified copy exists, so the
		// upgrade may proceed. The old copy stays and the cause is visible.
		log.Warn("ledger backup retention incomplete", "module", "ledger", "dir", dir, "kept", keep, "cause", pruneErr.Error())
	}
	return out, nil
}

// backupSpaceMargin covers SQLite's own temporary pages and the manifest.
const backupSpaceMargin = 16 << 20

// requireBackupSpace refuses the copy up front, with the numbers, when the
// backup folder cannot hold it: VACUUM INTO writes every used page of the
// ledger. An unreadable free-space figure is logged and the copy is tried.
func (l *Ledger) requireBackupSpace(ctx context.Context, dir string, log *slog.Logger) error {
	space, err := l.Space(ctx)
	if err != nil {
		log.Warn("ledger backup space check unavailable; trying the copy", "module", "ledger", "dir", dir, "cause", err.Error())
		return nil
	}
	needed := uint64(space.PageCount-space.FreePages)*uint64(space.PageSize) + backupSpaceMargin
	available, err := availableDiskBytes(dir)
	if err != nil {
		log.Warn("ledger backup free-space reading unavailable; trying the copy", "module", "ledger", "dir", dir, "cause", err.Error())
		return nil
	}
	log.Info("ledger backup space check", "module", "ledger", "receipt", true, "dir", dir, "needed_bytes", needed, "available_bytes", available,
		"needed", FormatBytes(needed), "available", FormatBytes(available))
	if available < needed {
		return fmt.Errorf("not enough free space: the copy needs about %s free in %q and %s is available", FormatBytes(needed), dir, FormatBytes(available))
	}
	return nil
}

// FormatBytes renders a byte count for operator-facing text.
func FormatBytes(n uint64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}
