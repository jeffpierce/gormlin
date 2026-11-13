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
	// Never close its homes/runtime out from under a partially built authority.
	w.finalizeMu.Lock()
	defer w.finalizeMu.Unlock()
	w.startup.Close()
	w.mu.RLock()
	normal := w.normal
	w.mu.RUnlock()
	result := errors.Join(w.sh.Err(), laneErr, computerErr)
	if normal != nil {
		result = errors.Join(result, normal.closeOwners())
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
