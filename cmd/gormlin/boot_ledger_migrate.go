package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// preMigrationBackupsKept bounds the verified copies boot keeps from earlier
// upgrades. Retention is contract row P9 (Jeff's call); three keeps the copy
// from the last few builds without letting a large ledger fill the disk.
const preMigrationBackupsKept = 3

// partialUpgradesKept bounds the partly upgraded files automatic restores
// set aside for one failed upgrade (same from/target): a build whose step
// keeps failing would otherwise add a ledger-sized file on every launch.
const partialUpgradesKept = 1

// bootMigration is what this start may do around the schema upgrade.
type bootMigration struct {
	// adoptedFrom is the source profile when this boot adopted a copy of it.
	// The copied ledger still names the source's paths until the
	// configuration authority relocates them after migration, so a copy
	// taken now would, if restored later, point Gormlin back into the source
	// profile. The untouched source is the rollback point instead.
	adoptedFrom string
	// withoutBackup is --upgrade-ledger-without-backup: when the safety copy
	// cannot be made, upgrade anyway (WARN receipt) instead of refusing.
	withoutBackup bool
}

// migrateBootLedger fences every upgrade of an existing ledger with a
// verified copy, applies the pending steps, and on a partial failure puts the
// copy back so neither build is left stuck. closed reports that the ledger
// handle was released (the caller must not close it again).
func migrateBootLedger(ctx context.Context, l *ledger.Ledger, opts bootMigration, log *slog.Logger) (from, to int, closed bool, err error) {
	plan, err := l.PlanMigrations(ctx)
	if err != nil {
		return 0, 0, false, err
	}
	refusal := ""
	if plan.Refusal != nil {
		refusal = plan.Refusal.Check
	}
	log.Info("ledger migration plan", "module", "ledger", "receipt", true, "from", plan.From, "target", plan.Target,
		"pending", len(plan.Pending), "unknown_applied", fmt.Sprint(plan.Unknown), "refusal", refusal)
	if len(plan.Unknown) > 0 {
		_, _, cause := l.Migrate(ctx)
		backup := newestBackupBefore(ctx, l.Path(), plan.Target)
		log.Warn("ledger is newer than this build", "module", "ledger", "unknown_applied", fmt.Sprint(plan.Unknown),
			"max_schema", plan.Target, "restorable_backup", backup.Path)
		return plan.From, plan.From, false, &ledgerNewerSchemaError{Unknown: plan.Unknown, Max: plan.Target, Backup: backup, Cause: cause}
	}
	if plan.Refusal != nil {
		// Migrate would refuse before any step; nothing changes, so no copy.
		return plan.From, plan.From, false, refuseBootMigration(ctx, l, plan, plan.Refusal, log)
	}
	if !plan.HasPending() {
		from, to, err = l.Migrate(ctx)
		return from, to, false, err
	}
	var backup ledger.MigrationBackup
	noBackup := ""
	switch {
	case !plan.UpgradesExisting():
		noBackup = "a new ledger has nothing to protect"
	case opts.adoptedFrom != "":
		noBackup = "this start adopted a copy of " + opts.adoptedFrom + ", which stays unchanged as the rollback point"
	default:
		backup, err = l.BackupBeforeMigration(ctx, plan, preMigrationBackupsKept, log)
		if err != nil && !opts.withoutBackup {
			return plan.From, plan.From, false, fmt.Errorf("%w; to upgrade without a safety copy, start Gormlin once with --upgrade-ledger-without-backup", err)
		}
		if err != nil {
			noBackup = "started with --upgrade-ledger-without-backup after the safety copy failed: " + err.Error()
			log.Warn("ledger upgrading without a safety copy at the operator's request", "module", "ledger", "receipt", true,
				"from", plan.From, "target", plan.Target, "cause", err.Error(),
				"risk", "if a later step fails after an earlier one committed, neither this build nor the previous one may open the ledger")
		}
	}
	if noBackup != "" {
		log.Info("ledger pre-migration backup skipped", "module", "ledger", "receipt", true, "reason", noBackup,
			"from", plan.From, "target", plan.Target)
	}
	from, to, err = l.Migrate(ctx)
	if err == nil {
		return from, to, false, nil
	}
	if to == plan.From {
		var checksum *ledger.ChecksumMismatchError
		var gap *ledger.MigrationGapError
		var order *ledger.MigrationOrderError
		switch {
		case errors.As(err, &checksum):
			return from, to, false, refuseBootMigration(ctx, l, plan, &ledger.MigrationRefusal{Check: "checksum_mismatch", Version: checksum.Version, Name: checksum.Name, Err: err}, log)
		case errors.As(err, &gap):
			return from, to, false, refuseBootMigration(ctx, l, plan, &ledger.MigrationRefusal{Check: "applied_gap", Version: gap.Version, Err: err}, log)
		case errors.As(err, &order):
			return from, to, false, refuseBootMigration(ctx, l, plan, &ledger.MigrationRefusal{Check: "unknown_applied", Version: order.Version, Name: order.Name, Err: err}, log)
		}
	}
	failure := &ledgerMigrationFailure{From: plan.From, Reached: to, Target: plan.Target, BackupPath: backup.Path, NoBackup: noBackup, Cause: err}
	if to == plan.From || backup.Path == "" {
		state := "unchanged"
		if to != plan.From {
			state = "partially_upgraded_without_copy"
		}
		log.Error("ledger migration failed", "module", "ledger", "receipt", true, "from", plan.From, "reached", to,
			"target", plan.Target, "backup", backup.Path, "state", state, "cause", err.Error())
		return from, to, false, failure
	}
	// Steps committed before the failure: this build will fail again and the
	// previous build refuses the unknown versions. Put the verified copy back.
	// The copy was taken moments ago in this same start, before any step ran
	// and before any conversation work, so the transcript files already
	// agree with it and need no reconciling (unlike --restore-ledger).
	log.Error("ledger migration failed after committing steps; restoring the pre-migration copy", "module", "ledger",
		"receipt", true, "from", plan.From, "reached", to, "target", plan.Target, "backup", backup.Path, "cause", err.Error())
	if closeErr := l.Close(); closeErr != nil {
		failure.RestoreErr = fmt.Errorf("close the ledger before restore: %w", closeErr)
		return from, to, true, failure
	}
	label := fmt.Sprintf("partial-v%d-to-v%d", plan.From, plan.Target)
	receipt, restoreErr := ledger.RestoreFromBackupWith(ctx, l.Path(), backup.Path, ledger.RestoreOptions{MaxSchema: plan.From, SetAsideLabel: label}, log)
	if restoreErr != nil {
		failure.RestoreErr = restoreErr
		return from, to, true, failure
	}
	failure.Restored = &receipt
	if _, pruneErr := ledger.PruneSetAside(ledger.ReplacedDir(l.Path()), ledger.SetAsidePrefix(l.Path(), label), partialUpgradesKept, log); pruneErr != nil {
		log.Warn("ledger set-aside retention incomplete", "module", "ledger", "cause", pruneErr.Error())
	}
	return from, to, true, failure
}

// refuseBootMigration explains a pre-step refusal and names the newest copy
// this build could return to.
func refuseBootMigration(ctx context.Context, l *ledger.Ledger, plan ledger.MigrationPlan, refusal *ledger.MigrationRefusal, log *slog.Logger) error {
	backup := newestBackupBefore(ctx, l.Path(), plan.Target)
	log.Error("ledger migration refused before any step", "module", "ledger", "receipt", true, "check", refusal.Check,
		"version", refusal.Version, "name", refusal.Name, "from", plan.From, "target", plan.Target,
		"restorable_backup", backup.Path, "cause", refusal.Err.Error())
	return &ledgerMigrationRefusal{Refusal: refusal, From: plan.From, Target: plan.Target, Backup: backup}
}

// ledgerReclaimThreshold returns free pages to the disk once the stream
// journal compaction (conversation.CompactSettledStreams) has freed a large
// share of the file; ordinary churn reuses free pages instead.
var ledgerReclaimThreshold = ledger.ReclaimThreshold{MinFreeBytes: 64 << 20, MinFreeShare: 0.25}

// reclaimLedgerSpace runs before domain traffic, the only time a VACUUM can
// hold the writer without stalling chat. A failure is a degradation (the
// file stays larger than it needs to be), never a boot failure.
func reclaimLedgerSpace(ctx context.Context, l *ledger.Ledger, log *slog.Logger) {
	if _, _, _, err := l.Reclaim(ctx, ledgerReclaimThreshold, log); err != nil {
		log.Warn("ledger reclaim failed; free pages stay in the file and are reused", "module", "ledger",
			"receipt", true, "error_type", fmt.Sprintf("%T", err), "cause", err.Error())
	}
}

// newestBackupBefore names the newest verified copy this build can open and
// the data-root guard would accept, for the boot hints. It never restores
// anything itself.
func newestBackupBefore(ctx context.Context, ledgerPath string, maxSchema int) ledger.BackupEntry {
	entry, err := ledger.NewestRestorableBackupWhere(ledger.BackupDir(ledgerPath), maxSchema, func(entry ledger.BackupEntry) error {
		return restoreKeepsDataRoot(ctx, ledgerPath, entry.Path, "")
	})
	if err != nil {
		return ledger.BackupEntry{}
	}
	return entry
}
