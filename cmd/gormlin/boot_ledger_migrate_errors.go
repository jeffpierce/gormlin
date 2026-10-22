package main

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// ledgerMigrationFailure explains a failed upgrade in the words the boot
// alert shows: which step failed, what state the ledger was left in, and how
// to get back to work.
type ledgerMigrationFailure struct {
	From, Reached, Target int
	BackupPath            string
	// NoBackup names why no safety copy was taken (a new ledger, a profile
	// adoption whose untouched source is the rollback point, or an explicit
	// --upgrade-ledger-without-backup).
	NoBackup   string
	Restored   *ledger.RestoreReceipt
	RestoreErr error
	Cause      error
}

func (e *ledgerMigrationFailure) Error() string {
	head := fmt.Sprintf("the ledger upgrade from schema %d to %d failed", e.From, e.Target)
	switch {
	case e.Reached == e.From:
		copy := "safety copy: " + e.BackupPath
		if e.BackupPath == "" {
			copy = "no safety copy: " + e.NoBackup
		}
		return fmt.Sprintf("%s (%v); the failed step was rolled back, nothing was changed, and the previous Gormlin build can still open this ledger (%s)", head, e.Cause, copy)
	case e.Restored != nil:
		return fmt.Sprintf("%s after reaching %d (%v); Gormlin restored the safety copy taken before the upgrade, so the ledger is back at schema %d and the previous Gormlin build can open it; the partly upgraded file was kept at %s",
			head, e.Reached, e.Cause, e.Restored.SchemaVersion, e.Restored.RetainedPath)
	case e.BackupPath == "":
		return fmt.Sprintf("%s after reaching %d (%v); no safety copy was taken (%s), so the ledger stays at schema %d", head, e.Reached, e.Cause, e.NoBackup, e.Reached)
	default:
		return fmt.Sprintf("%s after reaching %d (%v) and the automatic restore did not complete (%v); quit Gormlin and run gormlin --restore-ledger=%q to return to the copy taken before the upgrade",
			head, e.Reached, e.Cause, e.RestoreErr, e.BackupPath)
	}
}

func (e *ledgerMigrationFailure) Unwrap() error { return e.Cause }

// ledgerMigrationRefusal explains a ledger this build refuses before running
// any upgrade step: nothing was changed and no copy was needed.
type ledgerMigrationRefusal struct {
	Refusal      *ledger.MigrationRefusal
	From, Target int
	Backup       ledger.BackupEntry
}

func (e *ledgerMigrationRefusal) Error() string {
	r := e.Refusal
	var what string
	switch r.Check {
	case "checksum_mismatch":
		what = fmt.Sprintf("this ledger already has upgrade step %d (%q) applied, and this Gormlin build's step %d is different (two builds disagree about that step); nothing was changed. Run the Gormlin build that applied step %d",
			r.Version, r.Name, r.Version, r.Version)
	case "applied_gap":
		what = fmt.Sprintf("this ledger's applied upgrade steps skip step %d, so this build cannot tell what state it is in; nothing was changed. Run the Gormlin build that last opened it", r.Version)
	case "registry_gap":
		return fmt.Sprintf("this Gormlin build is missing its own upgrade step %d (a defect in this build); nothing was changed, and the previous Gormlin build can still open this ledger", r.Version)
	case "unknown_applied":
		what = fmt.Sprintf("this ledger has upgrade step %d (%q) applied, which this Gormlin build does not know; nothing was changed. Run the newer Gormlin build that applied it", r.Version, r.Name)
	default:
		what = fmt.Sprintf("this build refused the ledger before upgrading it (%v); nothing was changed", r.Err)
	}
	return what + restoreHint(e.Backup)
}

func (e *ledgerMigrationRefusal) Unwrap() error { return e.Refusal }

// ledgerNewerSchemaError explains a ledger upgraded by a newer build.
type ledgerNewerSchemaError struct {
	Unknown []int
	Max     int
	Backup  ledger.BackupEntry
	Cause   error
}

func (e *ledgerNewerSchemaError) Error() string {
	return fmt.Sprintf("this ledger was upgraded by a newer Gormlin build (schema %v); this build supports schema %d; run the newer Gormlin build%s",
		e.Unknown, e.Max, restoreHint(e.Backup))
}

func (e *ledgerNewerSchemaError) Unwrap() error { return e.Cause }

// restoreHint offers the newest copy this build can open and says what
// going back to it costs.
func restoreHint(backup ledger.BackupEntry) string {
	if backup.Path == "" {
		return ""
	}
	return fmt.Sprintf(", or quit Gormlin and return to the copy taken %s with gormlin --restore-ledger=%q. Everything recorded after that copy (conversation turns, new conversations, settings, credentials, usage) is then no longer active; it is set aside with the current file, not deleted",
		backup.TakenAt().UTC().Format("2006-01-02 15:04 UTC"), backup.Path)
}
