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

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	logFileName = "gormlin.log.jsonl"
)

// boot runs the startup route in order, emitting a receipt=true line after
// every stage: diag sinks -> config seed -> homes open ->
// standing main -> window (runWindow: assets, message authority,
// lanes, shell, bridge, host.ready) -> run -> orderly reverse shutdown.
// --dump-transcript and --no-window take the headless path instead, where
// the message authority is not constructed. Any failure exits non-zero with
// the typed cause named on stderr through the diag sinks; nothing is
// swallowed.
func boot(flags cliFlags, stdout, stderr io.Writer, gate Gate, gateErr error) int {
	bootStarted := time.Now().UTC()
	var openedHomes *homes.Homes
	ctx, stop, quitReceipt := notifyBootQuit(withBootWindowLifetime(platformBootContext(), !flags.noWindow && !flags.dumpTranscript))
	defer stop()

	// The stderr sink exists before anything that can fail, so an induced
	// failure (an unwritable data root, observation 9) still reports its
	// typed cause through a diag sink rather than a bare panic. It is
	// asynchronous and bounded (diag.AsyncSink): a parent that stops draining
	// the pipe costs dropped stderr lines, never a blocked goroutine — the
	// synchronous version froze the shell's STA thread on its first receipt
	// and hung the process.
	stderrSink := diag.NewAsyncSink(diag.NewStderrSink(stderr), diag.DefaultStderrQueueCapacity)
	ring := diag.NewRing()
	sessionID := string(seam.NewOpaqueID())
	ringHandler := diag.NewRingHandler(ring)
	early := slog.New(diag.New(stderrSink, ringHandler)).With("session_id", sessionID)
	quitReceipt(early)

	// Resolve the clicked notification's profile before any profile writes.
	var activationErr error
	flags, activationErr = notificationProfileFlags(flags, early)
	if activationErr != nil {
		return failBoot(ctx, early, linkProfileStage(activationErr), activationErr, nil, nil, stderrSink, flags)
	}
	// Resolve the effective bootstrap identity before opening writable state.
	if flags.dumpTranscript && flags.adoptProfileFrom != "" {
		return failBoot(ctx, early, "profile-adoption", errors.New("--dump-transcript cannot adopt a profile; run adoption separately"), nil, nil, stderrSink, flags)
	}
	profile, err := prepareBootProfile(ctx, flags, early)
	if err != nil {
		return failBoot(ctx, early, "profile-adoption", err, nil, nil, stderrSink, flags)
	}
	defer func() {
		if mayReleaseProfile(openedHomes) {
			_ = profile.instance.Close()
		}
	}()
	cfg, sources, err := resolveBootConfig(flags, profile, early)
	if err != nil {
		return failBoot(ctx, early, "config-seed", err, nil, nil, stderrSink, flags)
	}
	launchRoot := cfg.DataRoot
	flags.bootDataRoot = launchRoot
	if flags.dumpTranscript {
		if err := dumpBootTranscript(ctx, stdout, launchRoot, early); err != nil {
			return failBoot(ctx, early, "dump-transcript", err, nil, nil, stderrSink, flags)
		}
		_ = stderrSink.CloseWithin(stderrFlushTimeout)
		return exitOK
	}
	instance, forwarded, err := claimPreparedInstance(ctx, flags, profile, launchRoot, early)
	if err != nil {
		reportProfileAdoption(early, profile)
		return failBoot(ctx, early, "single-instance", err, nil, nil, stderrSink, flags)
	}
	defer func() {
		if mayReleaseProfile(openedHomes) {
			_ = instance.Close()
		}
	}()
	if forwarded {
		reportProfileAdoption(early, profile)
		fmt.Fprintf(stdout, "gormlin: launch acknowledged by the running host (root %s)\n", instance.Names().Key)
		_ = stderrSink.CloseWithin(stderrFlushTimeout)
		return exitOK
	}
	if instance.Primary() {
		if err := instance.PrepareRoot(launchRoot); err != nil {
			return failBoot(ctx, early, "single-instance", err, nil, nil, stderrSink, flags)
		}
	}
	logsDir := filepath.Join(launchRoot, "logs")
	logPath := filepath.Join(logsDir, logFileName)
	if err := ring.SeedPrevious(logPath, diag.PreviousLogReadLimit); err != nil {
		early.Warn("previous diagnostics could not be read", "effect", "earlier_sessions_not_shown_in_diagnostics", "module", "cli", "cause", "previous_log_unreadable")
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return failBoot(ctx, early, "diag-sinks", err, nil, nil, stderrSink, flags)
	}
	initialFileSink, err := diag.NewRetainedFileSink(logPath, "json", diag.DefaultLogFileMaxBytes,
		diag.DefaultLogRetentionBudgetBytes, diag.DefaultLogRetentionAge)
	if err != nil {
		return failBoot(ctx, early, "diag-sinks", err, nil, nil, stderrSink, flags)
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
		"data_root_source", effectiveDataRootSource(sources),
		"max_bytes", int64(diag.DefaultLogFileMaxBytes), "retention_budget_bytes", diag.DefaultLogRetentionBudgetBytes,
		"retention_age_days", int64(diag.DefaultLogRetentionAge.Hours()/24),
		"queue_capacity", diag.DefaultFileSinkQueueCapacity,
		// The next boot's previous-session scan reads these two: pid tells the
		// main process's crash report from a CEF helper's, window_owner tells a
		// session this profile's instance lock proves dead from a headless one.
		"pid", os.Getpid(), "window_owner", instance.Primary() && !flags.noWindow, "writer_owner", instance.Primary())
	log.Info("data ownership selected", "module", "singleinstance", "receipt", true,
		"bootstrap_root", profile.root, "data_root", cfg.DataRoot, "root_key", instance.Names().Key, "link_profile_source", flags.linkProfileSource)
	for _, source := range sources {
		log.Info("configuration field", "module", "config", "field", source.Field, "value", source.Value, "source", source.From)
	}
	reportProfileAdoption(log, profile)
	reportStaleInstanceSocket(log, instance)
	reportLaunchConsole(log)
	armGoroutineDump(log, logsDir, flags.dumpGoroutinesAfterSeconds)
	armCPUProfile(log, logsDir, flags.cpuProfileAfterSeconds, flags.cpuProfileSeconds)
	crashReported := armCrashOutput(log, logsDir, sessionID, instance.Primary() && !flags.noWindow)

	// Stage: cef-gate. The gate itself already ran as main()'s FIRST
	// statement; this is its durable receipt, plus the typed
	// degradation cause when the engine is missing. Headless work may continue
	// without CEF; a windowed launch requires CEF because it owns the shell.
	log.Info("boot receipt", gate.Receipt()...)
	if gateErr != nil {
		log.Warn("cef gate degraded", "effect", "browser_unavailable_until_cef_is_present", "module", "cli", "receipt", true, "stage", "cef-gate",
			"error_type", fmt.Sprintf("%T", gateErr), "error", gateErr.Error())
	}

	// Reuse the captured seed; never resolve a different identity after claim.
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "config-seed",
		"fields", len(sources))

	// Stage: homes open. Transcripts, settings, the usage log and job
	// files live under the data root; nothing is read until used.
	l, err := homes.Open(cfg.DataRoot, log)
	if err != nil {
		return failBoot(ctx, log, "homes-open", err, nil, fileSink, stderrSink, flags)
	}
	openedHomes = l
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "homes-open", "data_root", cfg.DataRoot)

	authority, startConfig, stopConfig, err := openLiveConfig(ctx, l, cfg, flags, profile.options, log, handler, loggingConsumer{slot: fileSink, diagnostics: diagnostics})
	if err != nil {
		return failBoot(ctx, log, "config-authority", err, l, fileSink, stderrSink, flags)
	}
	_, _, observedFormat, observedPath, _ := fileSink.State()
	if err := ring.SeedPreviousFormatBefore(observedPath, diag.PreviousLogReadLimit, observedFormat, previousSessionCutoff(bootStarted, instance).at); err != nil {
		log.Warn("previous diagnostics could not be read from active log sink", "effect", "earlier_sessions_not_shown_in_diagnostics", "module", "cli", "cause", "previous_log_unreadable")
	}
	previousExit := reportPreviousSession(log, observedPath, previousSessionCutoff(bootStarted, instance), sessionID, instance.Primary() && !flags.noWindow, crashReported)
	defer stopConfig()
	// Stage: interrupted work. The window owner settles jobs and goals left
	// running by a process that is gone, knowing how it ended (boot_interrupted.go).
	if stage, err := settleInterruptedWork(l, instance.Primary() && !flags.noWindow, previousExit, log); err != nil {
		return failBoot(ctx, log, stage, err, l, fileSink, stderrSink, flags)
	}
	usageStore := buildUsageStore(l, authority, log)
	transcripts, err := openBootTranscriptStore(l, authority.Current().Config, profile, log)
	if err != nil {
		return failBoot(ctx, log, "transcript-authority", err, l, fileSink, stderrSink, flags)
	}
	// Stage: standing main. EnsureStandingMain logs created|found with ids.
	st, err := conversation.EnsureStandingMain(ctx, l, log)
	if err != nil {
		stopConfig()
		return failBoot(ctx, log, "standing-main", err, l, fileSink, stderrSink, flags)
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "standing-main",
		"conversation_id", st.ConversationID, "head_id", st.HeadID, "generation", st.Generation)
	if err := registerBootDiagnostics(diagnostics, sessionID, bootStarted, cfg, sources, gate, l, logsDir); err != nil {
		return failBoot(ctx, log, "diagnostic-wiring", err, l, fileSink, stderrSink, flags)
	}
	if err := registerDurabilityDiagnostics(diagnostics, l, transcripts, authority); err != nil {
		return failBoot(ctx, log, "diagnostic-wiring", err, l, fileSink, stderrSink, flags)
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
		closeOwner := releaseInstance(instance, log)
		err := runHeadless(runCtx, flags, stdout, l, usageStore, authority, startConfig, st.ConversationID, instance, log)
		stopConfig()
		if err != nil {
			if exitDeadlineExpired(runCtx, flags.exitAfterSeconds) && err == context.DeadlineExceeded {
				log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "run-complete", "reason", "exit-after-seconds")
				return shutdown(log, l, fileSink, stderrSink, closeOwner)
			}
			return failBoot(ctx, log, "headless", err, l, fileSink, stderrSink, flags, closeOwner)
		}
		return shutdown(log, l, fileSink, stderrSink, closeOwner)
	}
	if gate.EngineMissing {
		cause := gateErr
		if cause == nil {
			cause = &ErrBrowserEngineMissing{Code: ErrCodeBrowserEngineMissing,
				ReleaseDir: gate.ReleaseDir, Reason: gate.Reason}
		}
		return failBoot(ctx, log, "cef-gate", cause, l, fileSink, stderrSink, flags)
	}

	// Bind the already-claimed instance to the window activation consumer.
	activation := newActivationRelay(ctx, log)
	closeActivation := openActivationRoute(activation, instance, launchRoot, flags.activationURI, flags.noActivationRegistration, log)
	defer func() {
		if mayReleaseProfile(openedHomes) {
			closeActivation()
		}
	}()
	registerDefaultBrowser(flags, launchRoot, log)

	// Stage: window. runWindow owns assets-materialize, the message
	// authority, bridge lanes, shell start, bridge attach, host.ready, the
	// run wait, and its own reverse teardown; boot.go keeps homes and diag
	// teardown. The standing coordinate converts to the seam shape exactly
	// the way conversation.Store.EnsureStandingMain does (store.go:96-105).
	snapshot := authority.Current()
	runCtx, stopRun := withRunDeadline(ctx, flags.exitAfterSeconds)
	defer stopRun()
	reason, err := runWindow(runCtx, windowDeps{
		instance:        instance,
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
		// The request reason is separate from cleanup. A joined deadline error
		// must not hide another retained shutdown failure.
		stage := "window"
		var creation *windowPreSurfaceError
		if errors.As(err, &creation) {
			stage = creation.stage
		}
		return failBoot(ctx, log, stage, err, l, fileSink, stderrSink, flags, closeActivation)
	}
	log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "run-complete", "reason", reason)
	return shutdown(log, l, fileSink, stderrSink, closeActivation)
}

// The --dump-transcript output path lives in dump.go (moved there to keep
// this file under the 300-line house limit).
