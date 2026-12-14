package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// startupRetryMaximum is the longest wait between two startup attempts. A run
// of failures whose wait has reached it is the one WARN (startupStillFailing).
const startupRetryMaximum = 10 * time.Second

// startAutomaticStartup runs startup until it succeeds. A failed attempt is
// tried again, so its stage line (NoteStarting) is INFO; once the wait
// reaches its maximum the one WARN (startupStillFailing) names that attempt's
// failure and the first, and after failures the recovered receipt names the
// first, both at every level.
func (w *windowStartup) startAutomaticStartup() {
	w.workers.Add(1)
	go func() {
		defer w.workers.Done()
		attempt, delay, warned := 0, 250*time.Millisecond, false
		var first slog.Attr
		for w.ctx.Err() == nil {
			attempt++
			stage, err := w.startupAttempt(w.ctx)
			if err == nil {
				if attempt > 1 {
					diag.LogDurable(w.log, "startup recovered", "module", "providerhost", "receipt", true,
						"attempts", attempt, first)
				}
				w.repost()
				w.watchLateEnvironment()
				return
			}
			if w.ctx.Err() != nil {
				return
			}
			if attempt == 1 {
				first = slog.Group("first_failure", append([]any{"stage", stage}, providerStartupFailureAttributes(err)...)...)
			}
			w.startup.NoteStarting(stage, err, attempt, time.Now().Add(delay))
			if delay == startupRetryMaximum && !warned {
				warned = true
				w.startupStillFailing("startup still failing", attempt, stage, err, first)
			}
			w.repostRetried()
			if !waitStartupRetry(w.ctx, delay) {
				return
			}
			delay *= 2
			if delay > startupRetryMaximum {
				delay = startupRetryMaximum
			}
		}
	}()
}

// startupStillFailing is the one WARN of a retried startup step that keeps
// failing: written when the wait between attempts first reaches its maximum,
// naming this attempt's cause and the first one's, at every level like the
// retried lines it sums up (diag.LogRetryWarn).
func (w *windowStartup) startupStillFailing(msg string, attempt int, stage string, err error, first slog.Attr) {
	diag.LogRetryWarn(w.log, msg, append([]any{"module", "providerhost", "attempt", attempt, "stage", stage,
		"retry_ms", startupRetryMaximum.Milliseconds(), diag.KeyWillRetry, true,
		"effect", "providers stay unavailable; Gormlin keeps retrying every 10 s"},
		append(providerStartupFailureAttributes(err), first)...)...)
}

func (w *windowStartup) startupAttempt(ctx context.Context) (string, error) {
	ctx, finish, err := w.beginStartupWork(ctx)
	if err != nil {
		return "closing", err
	}
	defer finish()
	if w.d.bootStores != nil && w.d.usage == nil {
		waitStart := time.Now()
		stores, err := w.d.bootStores.waitAll(ctx)
		// Usage replay (usage-store span) is the usual last store to finish; this says how long startup
		// had to wait for it after the window was ready.
		w.log.Info("boot stage timing", "module", "cli", "receipt", true, "stage", "startup-waited-for-boot-stores",
			"waited_ms", time.Since(waitStart).Milliseconds(), "elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds(), "ok", err == nil)
		if err != nil {
			return "boot_stores", err
		}
		if err := configureWindowUsage(w.store, stores.usage); err != nil {
			return "window_usage", err
		}
		w.d.usage = stores.usage
		w.startRecoveryObservers()
	}
	w.mu.RLock()
	providers, options := w.providers, w.bootstrapOptions
	w.mu.RUnlock()
	if providers == nil {
		opened, captured, err := openHostProviderResourcesForLifetime(ctx, w.ctx, w.d.configAuthority, w.d.homes, w.d.usage, w.d.flags, w.log, w.registry)
		if err != nil {
			return "provider_resources", err
		}
		// A retry after a failed bootstrap reuses these options, so the operator's
		// --codex-executable reaches every attempt rather than only the first.
		w.mu.Lock()
		w.providers, w.bootstrapOptions = opened, captured
		w.mu.Unlock()
		providers = opened
		options = captured
	}
	// Publication is idempotent. An interrupted attachment keeps the same
	// opened graph reachable for Retry/Stay and the terminal owner join.
	if err := w.startup.AttachResources(ctx, providers); err != nil {
		return "provider_resources", err
	}
	if _, err := w.startup.Bootstrap(ctx, options); err != nil {
		return "providers", err
	}
	if err := w.finalize(ctx); err != nil {
		return w.normalCompositionStage(), err
	}
	return "", nil
}

func (w *windowStartup) watchLateEnvironment() {
	for {
		select {
		case <-w.ctx.Done():
			return
		case _, open := <-w.d.lateEnvironment:
			if !open {
				return
			}
			w.log.Info("late login environment preparation started", "module", "providerhost", "configuration_revision", w.d.configAuthority.Current().Revision)
			delay, warned := 250*time.Millisecond, false
			var first slog.Attr
			for attempt := 1; w.ctx.Err() == nil; attempt++ {
				attemptCtx, finish, err := w.beginStartupWork(w.ctx)
				if err == nil {
					err = w.providers.ReprepareEnvironment(attemptCtx, w.d.configAuthority)
					finish()
				}
				if err == nil {
					args := []any{"module", "providerhost", "configuration_revision", w.d.configAuthority.Current().Revision, "attempts", attempt}
					if attempt > 1 {
						// Retried until it succeeded: the first failure's cause reaches
						// the retained log at every level.
						diag.LogDurable(w.log, "late login environment preparation completed", append(args, "receipt", true, first)...)
					} else {
						w.log.Info("late login environment preparation completed", args...)
					}
					break
				}
				if attempt == 1 {
					first = slog.Group("first_failure", providerStartupFailureAttributes(err)...)
				}
				if delay == startupRetryMaximum && !warned {
					warned = true
					w.startupStillFailing("late login environment preparation still failing", attempt, "late_login_environment", err, first)
				}
				// It is tried again: each failure is one INFO line with its cause,
				// written at every level.
				diag.LogRetried(w.log, "late login environment preparation retry", append([]any{"effect", "provider_login_environment_not_ready_retrying",
					"module", "providerhost", "attempt", attempt, "retry_ms", delay.Milliseconds()}, providerStartupFailureAttributes(err)...)...)
				if !waitStartupRetry(w.ctx, delay) {
					return
				}
				delay *= 2
				if delay > startupRetryMaximum {
					delay = startupRetryMaximum
				}
			}
		}
	}
}

func waitStartupRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
