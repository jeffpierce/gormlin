package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/homes"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	logFileName = "gormlin.log.jsonl"
)

// boot runs the startup route in order, emitting a receipt=true line after
// every stage: diag sinks -> config seed -> ledger open -> ledger migrate ->
// standing main -> window (wave 2, runWindow: assets, message authority,
// lanes, shell, bridge, host.ready) -> run -> orderly reverse shutdown.
// --dump-transcript and --no-window take the headless path instead, where
// the message authority is not constructed. Any failure exits non-zero with
// the typed cause named on stderr through the diag sinks; nothing is
// swallowed.
func boot(flags cliFlags, stdout, stderr io.Writer, gate Gate, gateErr error) int {
	bootStarted := time.Now().UTC()
	ctx, stop := signal.NotifyContext(platformBootContext(), os.Interrupt)
	defer stop()

	// The stderr sink exists before anything that can fail, so an induced
	// failure (an unwritable data root, observation 9) still reports its
	// typed cause through a diag sink rather than a bare panic. It is
	// asynchronous and bounded (diag.AsyncSink): a parent that stops draining
	// the pipe costs dropped stderr lines, never a blocked goroutine — the
	// synchronous version froze the shell's STA thread on its first receipt
	// and hung the process (gormlin:729, fixed in the wave-4 close-out).
	stderrSink := diag.NewAsyncSink(diag.NewStderrSink(stderr), diag.DefaultStderrQueueCapacity)
	ring := diag.NewRing()
	sessionID := string(seam.NewOpaqueID())
	ringHandler := diag.NewRingHandler(ring)
	early := slog.New(diag.New(stderrSink, ringHandler)).With("session_id", sessionID)

	// Stage: diag sinks. The rotating file lives under the LAUNCH root (flag
	// or default). config.Seed resolves gormlin.json from the same root; a
	// data_root set inside that file re-roots the ledger but not this launch
	// log, which is a wave-1 limitation worth one comment, not a second sink.
	profile, err := prepareBootProfile(ctx, flags, early)
	if err != nil {
		return failBoot(early, "profile-adoption", err, nil, nil, stderrSink, flags)
	}
	launchRoot := profile.root
	if ledgerMaintenanceRequested(flags) {
		return runLedgerMaintenance(ctx, flags, profile, stdout, stderr, early, stderrSink, ringHandler)
	}
	instance, forwarded, err := claimWindowInstance(ctx, flags, launchRoot, early)
	if err != nil {
		return failBoot(early, "single-instance", err, nil, nil, stderrSink, flags)
	}
	defer instance.Close()
	if forwarded {
		fmt.Fprintf(stdout, "gormlin: launch acknowledged by the running host (root %s)\n", instance.Names().Key)
		_ = stderrSink.CloseWithin(stderrFlushTimeout)
		return exitOK
	}
	logsDir := filepath.Join(launchRoot, "logs")
	logPath := filepath.Join(logsDir, logFileName)
	if err := ring.SeedPrevious(logPath, diag.PreviousLogReadLimit); err != nil {
		early.Warn("previous diagnostics could not be read", "module", "cli", "cause", "previous_log_unreadable")
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return failBoot(early, "diag-sinks", err, nil, nil, stderrSink, flags)
	}
	initialFileSink, err := diag.NewRetainedFileSink(logPath, "json", diag.DefaultLogFileMaxBytes,
		diag.DefaultLogRetentionBudgetBytes, diag.DefaultLogRetentionAge)
	if err != nil {
		return failBoot(early, "diag-sinks", err, nil, nil, stderrSink, flags)
	}
	fileSink := diag.NewFileSinkSlot(initialFileSink, "json", logPath)
	handler := diag.New(stderrSink, fileSink.Handler(), ringHandler)
	handler.SetModules(flags.debugModules)
	log := slog.New(handler).With("session_id", sessionID)
	diagnostics := diaghost.New(ring, sessionID, logPath)
	publishLoggingState(fileSink, diagnostics, 0, diag.DefaultLogRetentionBudgetBytes)
	// internal/ledger's Migrate and transcript logging use slog.Default.
	slog.SetDefault(log)
	installProcessObserver(log)
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "diag-sinks",
		"stderr", true, "file", filepath.Join(logsDir, logFileName),
		"data_root_source", flags.dataRootSource(),
		"max_bytes", int64(diag.DefaultLogFileMaxBytes), "retention_budget_bytes", diag.DefaultLogRetentionBudgetBytes,
		"retention_age_days", int64(diag.DefaultLogRetentionAge.Hours()/24),
		"queue_capacity", diag.DefaultFileSinkQueueCapacity,
		// The next boot's previous-session scan reads these two: pid tells the
		// main process's crash report from a CEF helper's, window_owner tells a
		// session this profile's instance lock proves dead from a headless one.
		"pid", os.Getpid(), "window_owner", instance.Primary())
	reportStaleInstanceSocket(log, instance)
	armGoroutineDump(log, logsDir, flags.dumpGoroutinesAfterSeconds)
	armCrashOutput(log, logsDir, sessionID, instance.Primary())

	// Stage: cef-gate (w5b). The gate itself already ran as main()'s FIRST
	// statement (D4); this is its durable receipt, plus the typed
	// degradation cause when the engine is missing. Headless work may continue
	// without CEF; a windowed launch requires CEF because it owns the shell.
	log.Info("boot receipt", gate.Receipt()...)
	if gateErr != nil {
		log.Warn("cef gate degraded", "module", "cli", "receipt", true, "stage", "cef-gate",
			"error_type", fmt.Sprintf("%T", gateErr), "error", gateErr.Error())
	}

	// Stage: config seed. Launch flags seed the same configuration authority
	// later Admin/AI/watched-file edits change (CLAUDE.md); Seed logs one
	// line per field with its source before the receipt below.
	cfg, sources, err := config.SeedWithOptions(config.Flags{
		DataRoot: flags.dataRoot, DataRootSource: flags.dataRootSource(), Debug: flags.debug, DebugSet: flags.debugSet,
	}, profile.options, log)
	if err != nil {
		return failBoot(log, "config-seed", err, nil, fileSink, stderrSink, flags)
	}
	if profile.options.ProfileRelocation != nil {
		cfg, err = config.RelocateProfilePaths(cfg, profile.options.ProfileRelocation)
		if err != nil {
			return failBoot(log, "profile-relocation", err, nil, fileSink, stderrSink, flags)
		}
		copy := profile.options.ProfileRelocation.AdoptionReceipt
		cfg.LedgerPath = filepath.Join(copy.TargetRoot, copy.TargetLedgerRelative)
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "config-seed",
		"fields", len(sources))

	// Stage: ledger open. Open logs its own open receipt (identity,
	// journal_mode readback, sqlite_version, application_id readback).
	l, err := ledger.Open(ctx, cfg.LedgerPath, log)
	if err != nil {
		return failBoot(log, "ledger-open", err, nil, fileSink, stderrSink, flags)
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "ledger-open",
		"identity", l.Identity(), "path", l.Path())
	dataHomes, err := homes.Open(cfg.DataRoot, log)
	if err != nil {
		return failBoot(log, "homes-open", err, l, fileSink, stderrSink, flags)
	}
	l.UseHomes(dataHomes)
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "homes-open", "data_root", cfg.DataRoot)

	// Stage: ledger migrate. Version 1 is the ledger core (backup.go),
	// version 2 the conversation schema (conversation/schema.go init). An
	// upgrade of an existing ledger is fenced by a verified copy first, and
	// a partial failure restores it (boot_ledger_migrate.go).
	migration := bootMigration{withoutBackup: flags.upgradeLedgerWithoutBackup}
	if profile.options.ProfileRelocation != nil {
		migration.adoptedFrom = profile.options.ProfileRelocation.SourceRoot
	}
	from, to, released, err := migrateBootLedger(ctx, l, migration, log)
	if err != nil {
		if released {
			l = nil
		}
		return failBoot(log, "ledger-migrate", err, l, fileSink, stderrSink, flags)
	}
	reclaimLedgerSpace(ctx, l, log)
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "ledger-migrate",
		"from", from, "to", to)
	authority, startConfig, stopConfig, err := openLiveConfig(ctx, l, cfg, flags, profile.options, log, handler, loggingConsumer{slot: fileSink, diagnostics: diagnostics})
	if err != nil {
		return failBoot(log, "config-authority", err, l, fileSink, stderrSink, flags)
	}
	_, _, observedFormat, observedPath, _ := fileSink.State()
	if err := ring.SeedPreviousFormatBefore(observedPath, diag.PreviousLogReadLimit, observedFormat, bootStarted); err != nil {
		log.Warn("previous diagnostics could not be read from active log sink", "module", "cli", "cause", "previous_log_unreadable")
	}
	reportPreviousSession(log, observedPath, bootStarted, sessionID, instance.Primary())
	defer stopConfig()
	transcripts, err := openBootTranscriptStore(ctx, l, authority.Current().Config, profile, log)
	if err != nil {
		return failBoot(log, "transcript-authority", err, l, fileSink, stderrSink, flags)
	}
	// The journal compactor must stop before the ledger closes; every later
	// exit path calls stopConfig first, so it rides on that stop.
	stopJournal, stopConfigOnly := startJournalCompaction(ctx, transcripts, log), stopConfig
	stopConfig = func() { stopJournal(); stopConfigOnly() }

	// Stage: standing main. EnsureStandingMain logs created|found with ids.
	st, err := conversation.EnsureStandingMain(ctx, l, log)
	if err != nil {
		stopConfig()
		return failBoot(log, "standing-main", err, l, fileSink, stderrSink, flags)
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "standing-main",
		"conversation_id", st.ConversationID, "head_id", st.HeadID, "generation", st.Generation)
	if err := registerBootDiagnostics(diagnostics, sessionID, bootStarted, cfg, sources, gate, l, logsDir); err != nil {
		return failBoot(log, "diagnostic-wiring", err, l, fileSink, stderrSink, flags)
	}
	if err := registerDurabilityDiagnostics(diagnostics, l, transcripts); err != nil {
		return failBoot(log, "diagnostic-wiring", err, l, fileSink, stderrSink, flags)
	}
	lateEnvironment := make(chan struct{}, 1)
	environment := StartLoginShellEnvironment(ctx, log, func(status LoginEnvironmentStatus) {
		if status.Late {
			select {
			case lateEnvironment <- struct{}{}:
			default:
			}
		}
	})
	environment.WaitInitial()

	if flags.dumpTranscript || flags.noWindow {
		runCtx, stopRun := withRunDeadline(ctx, flags.exitAfterSeconds)
		defer stopRun()
		err := runHeadless(runCtx, flags, stdout, l, authority, startConfig, st.ConversationID, log)
		stopConfig()
		if err != nil {
			if exitDeadlineExpired(runCtx, flags.exitAfterSeconds) && errors.Is(err, context.DeadlineExceeded) {
				log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "run-complete", "reason", "exit-after-seconds")
				return shutdown(log, l, fileSink, stderrSink)
			}
			return failBoot(log, "headless", err, l, fileSink, stderrSink, flags)
		}
		return shutdown(log, l, fileSink, stderrSink)
	}
	if gate.EngineMissing {
		cause := gateErr
		if cause == nil {
			cause = &ErrBrowserEngineMissing{Code: ErrCodeBrowserEngineMissing,
				ReleaseDir: gate.ReleaseDir, Reason: gate.Reason}
		}
		return failBoot(log, "cef-gate", cause, l, fileSink, stderrSink, flags)
	}

	// Bind the already-claimed instance to the window activation consumer.
	activation := newActivationRelay(ctx, log)
	closeActivation := openActivationRoute(activation, instance, launchRoot, flags.activationURI, log)
	defer closeActivation()

	// Stage: window (wave 2). runWindow owns assets-materialize, the message
	// authority, bridge lanes, shell start, bridge attach, host.ready, the
	// run wait, and its own reverse teardown; boot.go keeps ledger and diag
	// teardown. The standing coordinate converts to the seam shape exactly
	// the way conversation.Store.EnsureStandingMain does (store.go:96-105).
	snapshot := authority.Current()
	runCtx, stopRun := withRunDeadline(ctx, flags.exitAfterSeconds)
	defer stopRun()
	reason, err := runWindow(runCtx, windowDeps{
		configAuthority: authority,
		diagnostics:     diagnostics,
		environment:     environment,
		lateEnvironment: lateEnvironment,
		startConfig:     startConfig,
		flags:           flags,
		cfg:             snapshot.Config,
		rev:             snapshot,
		gate:            gate,
		ledger:          l,
		store:           transcripts,
		standing: seam.Conversation{
			ConversationID:  seam.OpaqueID(st.ConversationID),
			HeadID:          seam.OpaqueID(st.HeadID),
			Generation:      int(st.Generation),
			StandingAgentID: seam.OpaqueID(st.StandingAgentID),
		},
		log:          log,
		activation:   activation,
		autorunStage: flags.autorunStage,
	}, flags.exitAfterSeconds)
	timedTeardown(log, "config", stopConfig)
	if err != nil {
		if exitDeadlineExpired(runCtx, flags.exitAfterSeconds) && errors.Is(err, context.DeadlineExceeded) {
			log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "run-complete", "reason", "exit-after-seconds")
			return shutdown(log, l, fileSink, stderrSink, closeActivation)
		}
		stage := "window"
		var creation *windowPreSurfaceError
		if errors.As(err, &creation) {
			stage = creation.stage
		}
		return failBoot(log, stage, err, l, fileSink, stderrSink, flags, closeActivation)
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "run-complete", "reason", reason)
	return shutdown(log, l, fileSink, stderrSink, closeActivation)
}

// The --dump-transcript output path lives in dump.go (moved by the wave-2
// join to keep this file under the 300-line house limit).
