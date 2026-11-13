package main

import (
	"context"
	"log/slog"
	"time"
)

func (w *windowStartup) startAutomaticStartup() {
	w.workers.Add(1)
	go func() {
		defer w.workers.Done()
		attempt, delay := 0, 250*time.Millisecond
		for w.ctx.Err() == nil {
			attempt++
			stage, err := w.startupAttempt(w.ctx)
			if err == nil {
				w.repost()
				w.watchLateEnvironment()
				return
			}
			if w.ctx.Err() != nil {
				return
			}
			w.startup.NoteStarting(stage, err, attempt, time.Now().Add(delay))
			w.repost()
			if !waitStartupRetry(w.ctx, delay) {
				return
			}
			delay *= 2
			if delay > 10*time.Second {
				delay = 10 * time.Second
			}
		}
	}()
}

func (w *windowStartup) startupAttempt(ctx context.Context) (string, error) {
	w.mu.RLock()
	providers, options := w.providers, w.bootstrapOptions
	w.mu.RUnlock()
	if providers == nil {
		opened, captured, err := openHostProviderResources(ctx, w.d.configAuthority, w.d.homes, w.d.usage, w.d.flags, w.log, w.registry)
		if err != nil {
			return "provider_resources", err
		}
		if err := w.startup.AttachResources(ctx, opened); err != nil {
			_ = closeHostProviders(opened, w.log)
			return "provider_resources", err
		}
		// A retry after a failed bootstrap reuses these options, so the operator's
		// --codex-executable reaches every attempt rather than only the first.
		w.mu.Lock()
		w.providers, w.bootstrapOptions = opened, captured
		w.mu.Unlock()
		options = captured
	}
	if _, err := w.startup.Bootstrap(ctx, options); err != nil {
		return "providers", err
	}
	if err := w.finalize(ctx); err != nil {
		return "workspace", err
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
			delay := 250 * time.Millisecond
			for attempt := 1; w.ctx.Err() == nil; attempt++ {
				err := w.providers.ReprepareEnvironment(w.ctx, w.d.configAuthority)
				if err == nil {
					w.log.Info("late login environment preparation completed", "module", "providerhost", "configuration_revision", w.d.configAuthority.Current().Revision, "attempts", attempt)
					break
				}
				// Warn on the transition to failing; the retries that follow are DEBUG.
				level := slog.LevelDebug
				if attempt == 1 {
					level = slog.LevelWarn
				}
				w.log.Log(w.ctx, level, "late login environment preparation retry", append([]any{"effect", "provider_login_environment_not_ready_retrying",
					"module", "providerhost", "attempt", attempt, "retry_ms", delay.Milliseconds()}, providerStartupFailureAttributes(err)...)...)
				if !waitStartupRetry(w.ctx, delay) {
					return
				}
				delay *= 2
				if delay > 10*time.Second {
					delay = 10 * time.Second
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
