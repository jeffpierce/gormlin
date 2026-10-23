package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// restoreLatest asks --restore-ledger for the newest verified copy.
const restoreLatest = "latest"

func registerLedgerFlags(fs *flag.FlagSet, flags *cliFlags) {
	fs.StringVar(&flags.restoreLedger, "restore-ledger", "",
		"replace this profile's ledger with a verified backup (a path, or \"latest\"), then exit; Gormlin must be closed; work recorded after the copy was taken is set aside under <ledger dir>/replaced, not deleted")
	fs.BoolVar(&flags.listLedgerBackups, "list-ledger-backups", false,
		"print this profile's ledger backups (newest first) and exit")
	fs.BoolVar(&flags.upgradeLedgerWithoutBackup, "upgrade-ledger-without-backup", false,
		"for this start only: upgrade the ledger schema even though the safety copy cannot be made (for example, not enough disk space); if a later step fails, neither build may open the ledger")
}

func ledgerMaintenanceRequested(flags cliFlags) bool {
	return flags.restoreLedger != "" || flags.listLedgerBackups
}

// validateLedgerFlags refuses combinations before any profile is touched,
// so a listing or a restore never adopts a profile as a side effect.
func validateLedgerFlags(flags cliFlags) error {
	switch {
	case flags.restoreLedger != "" && flags.listLedgerBackups:
		return errors.New("--restore-ledger and --list-ledger-backups are separate modes; run one at a time")
	case ledgerMaintenanceRequested(flags) && flags.adoptProfileFrom != "":
		return errors.New("--restore-ledger and --list-ledger-backups cannot be combined with --adopt-profile-from; adopt the profile in its own start first")
	case ledgerMaintenanceRequested(flags) && flags.upgradeLedgerWithoutBackup:
		return errors.New("--upgrade-ledger-without-backup applies to an ordinary start, not to --restore-ledger or --list-ledger-backups")
	}
	return nil
}

// runLedgerMaintenance is the explicit operational mode behind
// --list-ledger-backups and --restore-ledger. It claims the profile itself
// (even without a window) so a restore can never swap the file under a
// running host, records its receipts in the profile's rotating log, prints
// the outcome, and exits without opening the shell.
func runLedgerMaintenance(ctx context.Context, flags cliFlags, profile bootProfile, stdout, stderr io.Writer,
	early *slog.Logger, stderrSink *diag.AsyncSink, ringHandler slog.Handler) int {
	fail := func(stage string, err error, log *slog.Logger, sink *diag.FileSinkSlot) int {
		log.Error("ledger maintenance failed", "module", "ledger", "receipt", true, "stage", stage,
			"error_type", fmt.Sprintf("%T", err), "cause", err.Error())
		fmt.Fprintf(stderr, "gormlin: %s: %v\n", stage, err)
		if sink != nil {
			_ = sink.Close()
		}
		_ = stderrSink.CloseWithin(stderrFlushTimeout)
		return exitFailure
	}
	holder, err := singleinstance.Acquire(profile.root, early)
	if err != nil {
		return fail("single-instance", err, early, nil)
	}
	defer holder.Close()
	if !holder.Primary() {
		return fail("single-instance", fmt.Errorf("Gormlin is running for the profile at %s; quit it first so the ledger is not in use", profile.root), early, nil)
	}
	logPath := filepath.Join(profile.root, "logs", logFileName)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return fail("diag-sinks", err, early, nil)
	}
	fileSink, err := diag.NewRetainedFileSink(logPath, "json", diag.DefaultLogFileMaxBytes,
		diag.DefaultLogRetentionBudgetBytes, diag.DefaultLogRetentionAge)
	if err != nil {
		return fail("diag-sinks", err, early, nil)
	}
	slot := diag.NewFileSinkSlot(fileSink, "json", logPath)
	log := slog.New(diag.New(stderrSink, slot.Handler(), ringHandler))
	cfg, _, err := config.SeedWithOptions(config.Flags{DataRoot: flags.dataRoot, DataRootSource: flags.dataRootSource()}, profile.options, log)
	if err != nil {
		return fail("config-seed", err, log, slot)
	}
	ledgerPath := cfg.LedgerPath
	if relocation := profile.options.ProfileRelocation; relocation != nil {
		ledgerPath = filepath.Join(relocation.AdoptionReceipt.TargetRoot, relocation.AdoptionReceipt.TargetLedgerRelative)
	}
	dir := ledger.BackupDir(ledgerPath)
	if flags.listLedgerBackups {
		if err := printLedgerBackups(stdout, ledgerPath, dir); err != nil {
			return fail("ledger-backups", err, log, slot)
		}
	} else {
		if err := restoreLedgerFromFlag(ctx, flags.restoreLedger, ledgerPath, dir, cfg.DataRoot, stdout, log); err != nil {
			return fail("ledger-restore", err, log, slot)
		}
	}
	_ = slot.Close()
	_ = stderrSink.CloseWithin(stderrFlushTimeout)
	return exitOK
}

func restoreLedgerFromFlag(ctx context.Context, choice, ledgerPath, dir, profileRoot string, stdout io.Writer, log *slog.Logger) error {
	maxSchema := ledger.MaxRegisteredVersion()
	source := choice
	if strings.EqualFold(choice, restoreLatest) {
		// "latest" skips copies the data-root guard would refuse (for example
		// one taken before this profile was adopted from another folder).
		entry, err := ledger.NewestRestorableBackupWhere(dir, maxSchema, func(entry ledger.BackupEntry) error {
			return restoreKeepsDataRoot(ctx, ledgerPath, entry.Path, profileRoot)
		})
		if err != nil {
			return err
		}
		source = entry.Path
		log.Info("ledger restore selected the newest backup", "module", "ledger", "backup_path", source,
			"taken_at", entry.TakenAt(), "max_schema", maxSchema)
	}
	if err := restoreKeepsDataRoot(ctx, ledgerPath, source, profileRoot); err != nil {
		log.Warn("ledger restore refused", "module", "ledger", "receipt", true, "check", "data_root",
			"ledger_path", ledgerPath, "backup_path", source, "cause", err.Error())
		return err
	}
	root, err := filepath.Abs(filepath.Join(profileRoot, "transcripts"))
	if err != nil {
		return err
	}
	transcripts := &conversation.TranscriptRestore{Root: root, AsideDir: ledger.ReplacedDir(ledgerPath)}
	receipt, err := ledger.RestoreFromBackupWith(ctx, ledgerPath, source, ledger.RestoreOptions{MaxSchema: maxSchema, Companion: transcripts}, log)
	if err != nil {
		return err
	}
	logTranscriptRestore(log, transcripts.Receipt, receipt)
	printRestoreReceipt(stdout, receipt, transcripts.Receipt, maxSchema)
	return nil
}

func printLedgerBackups(out io.Writer, ledgerPath, dir string) error {
	entries, err := ledger.ListBackups(dir)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "ledger:  %s\nbackups: %s\nthis build opens schema up to %d\n", ledgerPath, dir, ledger.MaxRegisteredVersion())
	if len(entries) == 0 {
		fmt.Fprintln(out, "no backups yet (one is taken automatically before each schema upgrade)")
		return nil
	}
	table := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(table, "TAKEN (UTC)\tSCHEMA\tSIZE\tFILE")
	for _, entry := range entries {
		schema := "?"
		if entry.Manifest != nil {
			schema = fmt.Sprint(entry.Manifest.SchemaVersion)
		}
		name := entry.Name
		if entry.ManifestErr != "" {
			name += " (" + entry.ManifestErr + ")"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", entry.TakenAt().UTC().Format("2006-01-02 15:04:05"), schema, humanBytes(entry.Bytes), name)
	}
	return table.Flush()
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
