package main

import (
	"context"
	"log/slog"
	"time"
)

// startBootEnvironment starts the login-shell capture beside the store stages.
// On Windows and Linux the capture is "skipped" and finished at once; on macOS it
// runs the user's login shell in the background (up to 10 s).
//
// Who needs the captured environment: provider processes (the host environment
// is copied when a provider opens) and the tools the agent runs. Neither runs
// before the chat can paint, and nothing else in boot reads it. So boot no
// longer blocks on it: it is awaited by awaitBootEnvironment at the two places
// that need it, which are the start of provider startup (runWindow, just before
// startAutomaticStartup, where providers are opened) and the headless run. A
// capture that is still running after its 10 s wait is reported "late" and
// reapplied by watchLateEnvironment, as before.
func startBootEnvironment(ctx context.Context, log *slog.Logger) (*LoginEnvironmentCapture, <-chan struct{}, time.Time) {
	late := make(chan struct{}, 1)
	started := time.Now()
	capture := StartLoginShellEnvironment(ctx, log, func(status LoginEnvironmentStatus) {
		if status.Late {
			select {
			case late <- struct{}{}:
			default:
			}
		}
	})
	return capture, late, started
}

// startAutomaticStartupAfterEnvironment starts provider startup once the login
// environment capture has had its bounded wait. It keeps the worker accounting of
// startAutomaticStartup: the waiting goroutine is a window worker too.
func (w *windowStartup) startAutomaticStartupAfterEnvironment() {
	w.workers.Add(1)
	go func() {
		defer w.workers.Done()
		awaitBootEnvironment(w.d.environment, w.d.environmentStarted, "provider-startup", w.log)
		if w.ctx.Err() != nil {
			return
		}
		w.startAutomaticStartup()
	}()
}

// awaitBootEnvironment blocks for the capture (its own bounded wait) and logs the
// stage: elapsed_ms is the capture's whole life since it started, waited_ms is
// how long this caller was held. before names the consumer that waited.
func awaitBootEnvironment(capture *LoginEnvironmentCapture, started time.Time, before string, log *slog.Logger) {
	if capture == nil {
		return
	}
	waited := time.Now()
	status := capture.WaitInitial()
	log.Info("boot stage timing", "module", "cli", "receipt", true, "stage", "login-environment",
		"elapsed_ms", time.Since(started).Milliseconds(), "stage_ms", time.Since(started).Milliseconds(),
		"waited_ms", time.Since(waited).Milliseconds(), "awaited_by", before,
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds(),
		"state", status.State, "late", status.InitialWaitExpired && status.State == "capturing")
}
