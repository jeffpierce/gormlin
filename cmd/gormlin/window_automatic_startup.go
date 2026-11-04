package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerhost"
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
	providers := w.providers
	w.mu.RUnlock()
	options := providerhost.BootstrapOptions{}
	if providers == nil {
		opened, captured, err := openHostProviderResources(ctx, w.d.configAuthority, w.d.homes, w.d.usage, w.d.flags, w.log, w.registry)
		if err != nil {
			return "provider_resources", err
		}
		if err := w.startup.AttachResources(ctx, opened); err != nil {
			_ = closeHostProviders(opened, w.log)
			return "provider_resources", err
		}
		w.mu.Lock()
		w.providers = opened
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
			for w.ctx.Err() == nil {
				err := w.providers.ReprepareEnvironment(w.ctx, w.d.configAuthority)
				if err == nil {
					w.log.Info("late login environment preparation completed", "module", "providerhost", "configuration_revision", w.d.configAuthority.Current().Revision)
					break
				}
				w.log.Warn("late login environment preparation retry", "effect", "provider_login_environment_not_ready_retrying", "module", "providerhost", "cause_type", "provider_reprepare_failed", "retry_ms", delay.Milliseconds())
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
