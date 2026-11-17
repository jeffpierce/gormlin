package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// Configuration opens without writers. Provider bootstrap must finish before
// start is called, including on the headless path. Stop is safe before start.
func openLiveConfig(ctx context.Context, db *homes.Homes, seed config.Config, flags cliFlags, options config.InitialSeedOptions, log *slog.Logger, handler *diag.Handler, logging ...loggingConsumer) (*config.Authority, func() error, func(), error) {
	authority, err := config.OpenAuthorityWithOptions(ctx, db, seed, options, log)
	if err != nil {
		return nil, nil, nil, err
	}
	debugApplied, levelApplied := &lastApplied{}, &lastApplied{}
	authority.SubscribeConsumer("debug-selection", func(snapshot config.Snapshot) error { return applyDebugSelection(log, handler, snapshot, debugApplied) })
	authority.SubscribeConsumer("logging-level", func(snapshot config.Snapshot) error { return applyLoggingLevel(log, handler, snapshot, levelApplied) })
	if len(logging) != 0 && logging[0].slot != nil && logging[0].diagnostics != nil {
		consumer := logging[0]
		authority.SubscribeConsumer("logging-file-sink", func(snapshot config.Snapshot) error {
			// A bad persisted path is observable in host diagnostics, but it must
			// not make the rest of the application unavailable. The sink keeps the
			// previous working target and publishes the cause for the operator.
			if err := applyLoggingSink(log, consumer.slot, consumer.diagnostics, snapshot); err != nil {
				return &config.NonBlockingConsumerError{Err: err}
			}
			return nil
		})
	}
	if _, err := authority.Read(ctx); err != nil {
		authority.Close()
		return nil, nil, nil, err
	}
	var startMu sync.Mutex
	var stopOnce sync.Once
	started, launchApplied := false, !flags.debugSet
	var launchCommand *seam.ConfigApplyCommand
	stopRefresh := func() {}
	start := func() error {
		startMu.Lock()
		defer startMu.Unlock()
		if started {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !launchApplied {
			if launchCommand == nil {
				mods := append([]string{}, seed.DebugModules...)
				launchCommand = &seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), ExpectedRevision: authority.Current().Revision,
					Source: "cli", Patch: seam.ConfigPatch{DebugModules: &mods}}
			}
			receipt, err := authority.ApplyConfig(ctx, *launchCommand)
			if receipt.Outcome == "applied" {
				launchApplied = true
			}
			if err != nil {
				return err
			}
			if !launchApplied {
				if authority.Current().Revision != launchCommand.ExpectedRevision {
					launchCommand = nil
				}
				return fmt.Errorf("CLI debug configuration: %s", receipt.Message)
			}
		}
		// A committed CLI selection is never re-applied after a consumer error.
		// Read re-delivers consumers for the latest explicit live configuration.
		if _, err := authority.Read(ctx); err != nil {
			return err
		}
		stopFileWatch := startConfigFileWatch(ctx, authority, seed.BootstrapConfigPath, log)
		stopRefreshRead := startConfigRefresh(ctx, authority, log)
		stopRefresh = func() { stopFileWatch(); stopRefreshRead() }
		started = true
		return nil
	}
	stop := func() {
		stopOnce.Do(func() {
			startMu.Lock()
			defer startMu.Unlock()
			stopRefresh()
			authority.Close()
		})
	}
	return authority, start, stop, nil
}

// startConfigRefresh reads the configuration through its consumers once at
// start, then only when the settings change or a step is waiting to be
// retried: a consumer that failed its delivery, or a saved Palace profile
// change not yet applied to the native catalog (retried from its own retry
// time). Read re-delivers a failed revision and retries a pending profile
// effect; with nothing failed or pending, nothing runs.
func startConfigRefresh(ctx context.Context, authority *config.Authority, log *slog.Logger) func() {
	refreshCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		changes := statewatch.NewSignal()
		unsubscribe := authority.Subscribe(func(config.Snapshot) { changes.Raise() })
		defer unsubscribe()
		log.Info("configuration refresh started", "module", "config", "receipt", true,
			"wakes_on", "a settings change; a failed consumer's or pending Palace profile effect's retry")
		wasFailed := false
		retry := statewatch.Backoff{First: time.Second, Max: 30 * time.Second}
		statewatch.Loop{Wake: changes.C(), Pass: func(now time.Time) time.Time {
			readCtx, stop := context.WithTimeout(refreshCtx, time.Second)
			_, err := authority.Read(readCtx)
			stop()
			if err != nil && !wasFailed && refreshCtx.Err() == nil {
				log.Warn("configuration refresh failed", "module", "config", "cause", err.Error(), "effect", "retried on a backoff")
			} else if err == nil && wasFailed {
				log.Info("configuration refresh recovered", "module", "config", "revision", authority.Current().Revision)
			}
			wasFailed = err != nil
			retryAt, pending := authority.PalaceProfilesRetryAt()
			switch {
			case refreshCtx.Err() != nil:
				return time.Time{}
			case err == nil && !pending:
				retry.Reset()
				return time.Time{}
			case err == nil && retryAt.After(now):
				return retryAt
			}
			at := now.Add(retry.Next())
			if pending && retryAt.After(now) && retryAt.Before(at) {
				at = retryAt
			}
			return at
		}}.Run(refreshCtx)
	}()
	return func() { cancel(); <-done }
}
