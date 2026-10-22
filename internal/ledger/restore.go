package ledger

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// RestoreReceipt describes one activated restore (contract §10: verified
// before activation, rollback source retained).
type RestoreReceipt struct {
	LedgerPath     string `json:"ledger_path"`
	BackupPath     string `json:"backup_path"`
	RetainedPath   string `json:"retained_path,omitempty"`
	LedgerIdentity string `json:"ledger_identity"`
	SchemaVersion  int    `json:"schema_version"`
	ContentDigest  string `json:"content_digest"`
	Bytes          int64  `json:"bytes"`
	ManifestFound  bool   `json:"manifest_found"`
	// TakenAt is when the copy was made (its manifest, else the file time):
	// work recorded after it is not in the restored ledger.
	TakenAt       time.Time `json:"taken_at"`
	ReplacedCause string    `json:"replaced_cause,omitempty"`
	RestoredAt    time.Time `json:"restored_at"`
}

// RestoreCompanion moves state kept beside the ledger that must agree with
// the restored copy (the conversation transcript files) in the same restore.
type RestoreCompanion interface {
	// Prepare runs after the copy verified and before anything on disk
	// changes; an error refuses the restore.
	Prepare(ctx context.Context, backupPath string) error
	// Apply runs just before the ledger is replaced; Undo reverses it when
	// the activation fails.
	Apply(ctx context.Context) error
	Undo() error
}

// RestoreOptions tunes one restore. The zero value is a manual restore.
type RestoreOptions struct {
	MaxSchema int
	Companion RestoreCompanion
	// SetAsideLabel names the replaced file <base>-<label>-<stamp><ext> in
	// the replaced folder; empty means "replaced".
	SetAsideLabel string
}

// ReplacedDirName holds the ledger files a restore set aside. A manual
// restore's files are never removed by Gormlin; an automatic restore keeps
// only the newest partly upgraded file of the same failed upgrade.
const ReplacedDirName = "replaced"

var restoreSidecars = []string{"-wal", "-shm", "-journal"}

// RestoreFromBackup replaces the ledger file with a verified backup (a
// manual restore without companion state).
func RestoreFromBackup(ctx context.Context, ledgerPath, backupPath string, maxSchema int, log *slog.Logger) (RestoreReceipt, error) {
	return RestoreFromBackupWith(ctx, ledgerPath, backupPath, RestoreOptions{MaxSchema: maxSchema}, log)
}

// RestoreFromBackupWith replaces the ledger file with a verified backup. The
// ledger must not be open in any process (the caller holds the profile's
// single-instance claim). The replaced file and its WAL sidecars move to
// <ledger dir>/replaced; nothing is deleted. A backup whose identity differs
// from a readable current ledger is refused.
func RestoreFromBackupWith(ctx context.Context, ledgerPath, backupPath string, opts RestoreOptions, log *slog.Logger) (RestoreReceipt, error) {
	var receipt RestoreReceipt
	if ctx == nil {
		ctx = context.Background()
	}
	if log == nil {
		log = slog.Default()
	}
	target, err := filepath.Abs(filepath.Clean(ledgerPath))
	if err != nil {
		return receipt, fmt.Errorf("ledger: resolve ledger path: %w", err)
	}
	source, err := filepath.Abs(filepath.Clean(backupPath))
	if err != nil {
		return receipt, fmt.Errorf("ledger: resolve backup path: %w", err)
	}
	receipt.LedgerPath, receipt.BackupPath = target, source
	if sameBackupPath(target, source) {
		return receipt, refuseRestore("source", "the backup path is the ledger itself")
	}
	log.Info("ledger restore started", "module", "ledger", "receipt", true, "ledger_path", target, "backup_path", source, "max_schema", opts.MaxSchema)
	identity, manifest, bytes, digest, err := verifyRestoreSource(ctx, source, opts.MaxSchema)
	if err != nil {
		return receipt, logRestoreRefusal(log, receipt, err)
	}
	receipt.LedgerIdentity, receipt.SchemaVersion = identity.LedgerIdentity, identity.SchemaVersion
	receipt.ContentDigest, receipt.Bytes, receipt.ManifestFound = digest, bytes, manifest.ContentDigest != ""
	receipt.TakenAt = manifest.FinishedAt
	if receipt.TakenAt.IsZero() {
		if info, statErr := os.Stat(source); statErr == nil {
			receipt.TakenAt = info.ModTime().UTC()
		}
	}
	_, statErr := os.Stat(target)
	currentExists := statErr == nil
	if currentExists {
		current, inspectErr := inspectLedgerFile(ctx, target, false)
		switch {
		case inspectErr != nil:
			receipt.ReplacedCause = "current ledger unreadable: " + inspectErr.Error()
		case current.ApplicationID != openApplicationID:
			receipt.ReplacedCause = fmt.Sprintf("current file is not a Gormlin ledger (application_id=0x%08X)", current.ApplicationID)
		case current.LedgerIdentity != identity.LedgerIdentity:
			return receipt, logRestoreRefusal(log, receipt, refuseRestore("ledger_identity",
				"the backup belongs to ledger %s but this profile's ledger is %s", identity.LedgerIdentity, current.LedgerIdentity))
		default:
			receipt.ReplacedCause = fmt.Sprintf("current ledger at schema %d", current.SchemaVersion)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return receipt, fmt.Errorf("ledger: inspect current ledger: %w", statErr)
	}
	if opts.Companion != nil {
		if err := opts.Companion.Prepare(ctx, source); err != nil {
			return receipt, logRestoreRefusal(log, receipt, err)
		}
	}
	staged, err := stageRestoreCopy(source, target, digest)
	if err != nil {
		return receipt, fmt.Errorf("ledger: stage restore copy: %w", err)
	}
	defer func() {
		if staged != "" {
			_ = os.Remove(staged)
		}
	}()
	stamp := time.Now().UTC().Format("20060102T150405Z")
	undoCompanion := func() error { return nil }
	if opts.Companion != nil {
		if err := opts.Companion.Apply(ctx); err != nil {
			return receipt, errors.Join(fmt.Errorf("ledger: bring companion state in line with the restored copy: %w", err), opts.Companion.Undo())
		}
		undoCompanion = opts.Companion.Undo
	}
	if currentExists {
		receipt.RetainedPath, err = setAsideLedger(target, opts.SetAsideLabel, stamp)
		if err != nil {
			return receipt, errors.Join(fmt.Errorf("ledger: set the current ledger aside: %w", err), undoCompanion())
		}
	}
	if err := os.Rename(staged, target); err != nil {
		rollbackErr := restoreSetAside(receipt.RetainedPath, target)
		return receipt, errors.Join(fmt.Errorf("ledger: activate restored copy: %w", err), rollbackErr, undoCompanion())
	}
	staged = ""
	activated, err := inspectLedgerFile(ctx, target, false)
	if err == nil && (activated.LedgerIdentity != identity.LedgerIdentity || activated.SchemaVersion != identity.SchemaVersion) {
		err = fmt.Errorf("activated file reads ledger %s schema %d", activated.LedgerIdentity, activated.SchemaVersion)
	}
	if err != nil {
		failed := target + ".restore-failed-" + stamp
		_ = os.Rename(target, failed)
		rollbackErr := restoreSetAside(receipt.RetainedPath, target)
		return receipt, errors.Join(fmt.Errorf("ledger: restored copy did not verify after activation (kept at %q): %w", failed, err), rollbackErr, undoCompanion())
	}
	receipt.RestoredAt = time.Now().UTC()
	log.Info("ledger restore receipt", "module", "ledger", "receipt", true,
		"ledger_path", target, "backup_path", source, "retained_path", receipt.RetainedPath,
		"ledger_identity", receipt.LedgerIdentity, "schema_version", receipt.SchemaVersion,
		"content_digest", receipt.ContentDigest, "bytes", receipt.Bytes, "manifest_found", receipt.ManifestFound,
		"taken_at", receipt.TakenAt, "replaced", receipt.ReplacedCause)
	return receipt, nil
}

func logRestoreRefusal(log *slog.Logger, receipt RestoreReceipt, err error) error {
	check := "restore_failed"
	var refusal *RestoreRefusal
	if errors.As(err, &refusal) {
		check = refusal.Check
	}
	log.Warn("ledger restore refused", "module", "ledger", "receipt", true, "check", check,
		"ledger_path", receipt.LedgerPath, "backup_path", receipt.BackupPath, "cause", err.Error())
	return err
}

// stageRestoreCopy copies the backup beside the ledger (same volume, so the
// activation rename is atomic) and confirms the copy's digest.
func stageRestoreCopy(source, target, digest string) (string, error) {
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".restore-*")
	if err != nil {
		return "", err
	}
	path := out.Name()
	_, copyErr := io.Copy(out, in)
	syncErr := out.Sync()
	closeErr := out.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	_, copied, err := hashBackup(path)
	if err != nil || copied != digest {
		_ = os.Remove(path)
		if err == nil {
			err = fmt.Errorf("staged copy digest %s differs from backup %s", short(copied), short(digest))
		}
		return "", err
	}
	return path, nil
}
