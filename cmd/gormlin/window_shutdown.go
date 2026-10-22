package main

import (
	"context"
	"errors"
)

func (w *windowStartup) shutdown() error {
	w.retireShellChannel("host_shutdown")
	w.mu.Lock()
	w.closing = true
	w.mu.Unlock()
	if w.computer != nil {
		w.computer.RequestStop("host_shutdown")
	}
	w.gate.Close()
	w.cancel()
	var computerErr error
	if w.computer != nil {
		computerErr = w.computer.Close()
	}
	closeCtx, stop := context.WithTimeout(context.Background(), windowCloseTimeout)
	laneErr := w.lanes.Close(closeCtx)
	stop()
	// Cancellation is signalled above; retain shared owners until admitted
	// startup work acknowledges it, even if the lane drain budget expires.
	w.workers.Wait()
	w.reposts.Wait()
	// A cancellation-aware finalizer retains its owners until it has returned.
	// Never close its ledger/runtime out from under a partially built authority.
	w.finalizeMu.Lock()
	defer w.finalizeMu.Unlock()
	w.startup.Close()
	w.mu.RLock()
	normal := w.normal
	w.mu.RUnlock()
	result := errors.Join(w.sh.Err(), laneErr, computerErr)
	if normal != nil {
		if normal.goalUsage != nil {
			normal.goalUsage.Close()
		}
		if normal.pricing != nil {
			normal.pricing.Close()
		}
		if normal.codexInstall != nil {
			result = errors.Join(result, normal.codexInstall.Close())
		}
		if normal.presence != nil {
			normal.presence.Close()
		}
		if normal.discordHost != nil {
			result = errors.Join(result, normal.discordHost.Close())
		}
		if normal.heartbeats != nil {
			result = errors.Join(result, normal.heartbeats.Close())
		}
		if normal.alerts != nil {
			normal.alerts.Close()
		}
		if normal.dag != nil {
			normal.dag.Close()
		}
		if normal.work != nil {
			normal.work.Close()
		}
		result = errors.Join(result, normal.closePalaceOwners())
		if normal.localModels != nil {
			normal.localModels.Close()
		}
		if normal.onboardingAPIKey != nil {
			normal.onboardingAPIKey.Close()
		}
		if normal.workspaceChooser != nil {
			normal.workspaceChooser.Close()
		}
		normal.review.Close()
		normal.imports.Close()
		browserCtx, cancel := context.WithTimeout(context.Background(), windowCloseTimeout)
		result = errors.Join(result, normal.browser.Shutdown(browserCtx))
		cancel()
	}
	shellCtx, cancel := context.WithTimeout(context.Background(), windowCloseTimeout)
	result = errors.Join(result, w.sh.Stop(shellCtx))
	cancel()
	if normal != nil {
		normal.authority.Close()
	}
	w.log.Info("window receipt", "module", "cli", "receipt", true, "stage", "shutdown-session", "failed", result != nil)
	return result
}
