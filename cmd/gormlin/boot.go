package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	goalstore "github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	logFileName = "gormlin.log.jsonl"
)

// boot runs the startup route in order, emitting a receipt=true line after
// every stage: diag sinks -> config seed -> homes open ->
// standing main -> window (wave 2, runWindow: assets, message authority,
// lanes, shell, bridge, host.ready) -> run -> orderly reverse shutdown.
// --dump-transcript and --no-window take the headless path instead, where
// the message authority is not constructed. Any failure exits non-zero with
// the typed cause named on stderr through the diag sinks; nothing is
// swallowed.
func boot(flags cliFlags, stdout, stderr io.Writer, gate Gate, gateErr error) int {
	bootStarted := time.Now().UTC()
	ctx, stop, quitReceipt := notifyBootQuit(platformBootContext())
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
	quitReceipt(early)

	// Stage: diag sinks. The rotating file lives under the LAUNCH root (flag
	// or default). config.Seed resolves gormlin.json from the same root; a
	// data_root set inside that file re-roots the data folders but not this launch
	// log, which is a wave-1 limitation worth one comment, not a second sink.
	profile, err := prepareBootProfile(ctx, flags, early)
	if err != nil {
		return failBoot(early, "profile-adoption", err, nil, nil, stderrSink, flags)
	}
	launchRoot := profile.root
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
		early.Warn("previous diagnostics could not be read", "effect", "earlier_sessions_not_shown_in_diagnostics", "module", "cli", "cause", "previous_log_unreadable")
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
	// Transcript logging uses slog.Default.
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
	crashReported := armCrashOutput(log, logsDir, sessionID, instance.Primary())

	// Stage: cef-gate (w5b). The gate itself already ran as main()'s FIRST
	// statement (D4); this is its durable receipt, plus the typed
	// degradation cause when the engine is missing. Headless work may continue
	// without CEF; a windowed launch requires CEF because it owns the shell.
	log.Info("boot receipt", gate.Receipt()...)
	if gateErr != nil {
		log.Warn("cef gate degraded", "effect", "browser_unavailable_until_cef_is_present", "module", "cli", "receipt", true, "stage", "cef-gate",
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
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "config-seed",
		"fields", len(sources))

	// Stage: homes open. Transcripts, settings, the usage log and job
	// files live under the data root; nothing is read until used.
	l, err := homes.Open(cfg.DataRoot, log)
	if err != nil {
		return failBoot(log, "homes-open", err, nil, fileSink, stderrSink, flags)
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "homes-open", "data_root", cfg.DataRoot)

	// Stage: interrupted jobs. A job file whose state is still running was
	// owned by a process that is gone; show it interrupted.
	interrupted, err := l.Jobs.MarkInterrupted()
	if err != nil {
		return failBoot(log, "jobs-interrupted", err, l, fileSink, stderrSink, flags)
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "jobs-interrupted", "count", interrupted)
	// A goal's state lives in its goal body; the goals package settles an
	// active goal from the earlier run as blocked (interrupted) there.
	interruptedGoals, err := goalstore.MarkInterruptedAtBoot(l.Jobs, log)
	if err != nil {
		return failBoot(log, "goals-interrupted", err, l, fileSink, stderrSink, flags)
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "goals-interrupted", "count", interruptedGoals)
	authority, startConfig, stopConfig, err := openLiveConfig(ctx, l, cfg, flags, profile.options, log, handler, loggingConsumer{slot: fileSink, diagnostics: diagnostics})
	if err != nil {
		return failBoot(log, "config-authority", err, l, fileSink, stderrSink, flags)
	}
	_, _, observedFormat, observedPath, _ := fileSink.State()
	if err := ring.SeedPreviousFormatBefore(observedPath, diag.PreviousLogReadLimit, observedFormat, bootStarted); err != nil {
		log.Warn("previous diagnostics could not be read from active log sink", "effect", "earlier_sessions_not_shown_in_diagnostics", "module", "cli", "cause", "previous_log_unreadable")
	}
	reportPreviousSession(log, observedPath, bootStarted, sessionID, instance.Primary(), crashReported)
	defer stopConfig()
	usageStore := buildUsageStore(l, authority, log)
	transcripts, err := openBootTranscriptStore(l, authority.Current().Config, profile, log)
	if err != nil {
		return failBoot(log, "transcript-authority", err, l, fileSink, stderrSink, flags)
	}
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
	if err := registerDurabilityDiagnostics(diagnostics, l, transcripts, authority); err != nil {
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
		err := runHeadless(runCtx, flags, stdout, l, usageStore, authority, startConfig, st.ConversationID, log)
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
	registerDefaultBrowser(flags, launchRoot, log)

	// Stage: window (wave 2). runWindow owns assets-materialize, the message
	// authority, bridge lanes, shell start, bridge attach, host.ready, the
	// run wait, and its own reverse teardown; boot.go keeps homes and diag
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
		homes:           l,
		usage:           usageStore,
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
