package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// The last safety owner for partial startup is installed before checking any
// post-allocation error. Returning an error never releases the root under CEF.
func retainWindowNativeOwner(sh *shell.Shell, log *slog.Logger) (result error) {
	host := sh.CEFHost()
	if host == nil {
		return nil
	}
	// Also covers failures before windowStartup/browser composition exists.
	// Actual native retirement alone does not join layout/adapter/log tails.
	defer func() {
		result = errors.Join(result, host.RetireShellObservers(context.Background()), sh.Stop(context.Background()), host.WaitWindowlessRetired(context.Background()), host.WaitDispatchRetired(context.Background()))
	}()
	var declined *cef.ShutdownAttempt
	for {
		select {
		case <-host.Retired():
			return nil
		default:
		}
		if declined != nil {
			reopenCtx, stop := context.WithTimeout(context.Background(), windowCloseTimeout)
			reopenErr := declined.Reopen(reopenCtx)
			stop()
			if reopenErr != nil {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			declined = nil
			select {
			case <-host.QuitRequests():
			case <-host.Retired():
				return nil
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), windowCloseTimeout)
		err := host.Shutdown(ctx)
		cancel()
		if err == nil {
			return nil
		}
		log.Error("window native owner retained", "module", "cli", "receipt", true, "cause", err, "effect", "application_resources_retained")
		if errors.Is(err, cef.ErrCloseDeclined) {
			// Reopen only the exact matching Stay. A later quit starts a fresh attempt.
			declined = host.BeginShutdown("partial_startup")
		} else {
			time.Sleep(100 * time.Millisecond)
		}
	}
}
func (w *windowStartup) closeNative(ctx context.Context) error {
	if w.closeWork.resumePending {
		return w.resumeNormalWork(ctx)
	}
	if w.closeWork.nativeDeclined {
		if err := w.closeWork.nativeAttempt.Reopen(ctx); err != nil {
			return err
		}
		w.closeWork.resumePending = true
		return w.resumeNormalWork(ctx)
	}
	if host := w.sh.CEFHost(); host != nil && w.closeWork.nativeAttempt == nil {
		w.closeWork.nativeAttempt = host.BeginShutdown("application_quit")
	}
	w.mu.Lock()
	w.closing = true
	w.mu.Unlock()
	w.lanes.BeginReversibleClose()
	w.gate.BeginReversibleClose()
	w.cancelNormalComposition()
	if err := w.cancelStartupWork(ctx); err != nil {
		return err
	}
	w.finalizeMu.Lock()
	w.mu.RLock()
	normal := w.normal
	w.mu.RUnlock()
	w.finalizeMu.Unlock()
	if err := w.fenceNormalWork(ctx, normal); err != nil {
		return err
	}
	var err error
	if normal != nil && normal.browser != nil && normal.browser.adapter != nil {
		err = normal.browser.Shutdown(ctx)
	} else if host := w.sh.CEFHost(); host != nil {
		err = host.Shutdown(ctx)
		if errors.Is(err, cef.ErrCloseDeclined) {
			w.closeWork.nativeDeclined = true
			if reopenErr := w.closeWork.nativeAttempt.Reopen(ctx); reopenErr != nil {
				return reopenErr
			}
		}
	}
	if errors.Is(err, cef.ErrCloseDeclined) {
		w.closeWork.resumePending = true
		return w.resumeNormalWork(ctx)
	}
	return err
}
func (w *windowStartup) shutdown() error {
	w.announceShutdown(true)
	// Error/partial-startup callers retain the same graph and continue observing
	// its attempt. Explicit Stay is the only path that returns to live admission.
	for {
		ctx, cancel := context.WithTimeout(context.Background(), windowCloseTimeout)
		err := w.closeNative(ctx)
		cancel()
		if err == nil {
			return w.shutdownOwners()
		}
		if errors.Is(err, cef.ErrCloseDeclined) {
			if host := w.sh.CEFHost(); host != nil {
				<-host.QuitRequests()
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}
func (w *windowStartup) runWindowLifetime(requests context.Context, host *cef.Host, exitAfter int, lost, restart <-chan struct{}) (string, error) {
	// Boot owns the diagnostic deadline. Consume its request once; Stay must
	// not be followed by a second timer representing the same quit intent.
	interrupted := requests.Done()
	platform := platformQuitRequested()
	signals := bootWindowQuitRequests(requests)
	for {
		reason := "native-quit-requested"
		select {
		case <-w.sh.Done():
			reason = "shell-closed"
		case <-host.QuitRequests():
		case <-signals:
			reason = "interrupt"
		case <-restart:
			reason = "restart-requested"
		case <-platform:
		case <-interrupted:
			reason = "interrupt"
			if exitDeadlineExpired(requests, exitAfter) {
				reason = "exit-after-seconds"
			}
			interrupted = nil
		case <-lost:
			reason = "shell-renderer-unrecoverable"
			lost = nil
		}
		w.announceShutdown(true)
		quitStarted := time.Now()
		for try := 1; ; try++ {
			ctx, cancel := context.WithTimeout(context.Background(), windowCloseTimeout)
			err := w.closeNative(ctx)
			cancel()
			if err == nil {
				w.log.Info("app.quit.native_closed", "module", "cli", "receipt", true, "reason", reason, "tries", try, "elapsed_ms", time.Since(quitStarted).Milliseconds())
				return reason, w.shutdownOwners()
			}
			if !errors.Is(err, cef.ErrCloseDeclined) {
				// The owner that held the close logs its own line (browser close still
				// waiting); this one counts the tries whichever step returned.
				w.log.Warn("app.quit.still_closing", "module", "cli", "receipt", true, "reason", reason, "try", try,
					"elapsed_ms", time.Since(quitStarted).Milliseconds(), "cause", err.Error(), "effect", "application still open; the close is tried again")
			}
			if errors.Is(err, cef.ErrCloseDeclined) {
				if reason == "restart-requested" {
					w.log.Info("app.restart.declined", "module", "singleinstance", "receipt", true, "cause", "page_close_declined")
					recordExitRunning() // the restart did not happen; a later crash must not read as one
				}
				w.announceShutdown(false)
				break
			}
			// Observation budgets are not quit decisions. Keep the shell, callbacks,
			// save retry controls and all outer defers alive while this owner settles.
			time.Sleep(100 * time.Millisecond)
		}
	}
}
