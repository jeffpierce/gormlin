//go:build darwin

package cef

/*
#include "shim.h"
int shim_mac_close_rank(int handle);
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"sort"
)

// Shutdown retires embedded content before its parent shell, then shuts down
// CEF on its owner thread. The AppKit boundary must return to that same pump.
func (h *Host) Shutdown(ctx context.Context) error {
	if h == nil {
		return ErrHostClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	h.shutdownMu.Lock()
	defer h.shutdownMu.Unlock()
	select {
	case <-h.doneCh:
		return nil
	default:
	}
	var content, shell []Handle
	if err := h.DoContext(ctx, func() error {
		h.mu.Lock()
		live := make([]Handle, 0, len(h.handles))
		for handle := range h.handles {
			live = append(live, handle)
		}
		h.mu.Unlock()
		sort.Slice(live, func(i, j int) bool { return live[i] < live[j] })
		for _, handle := range live {
			switch C.shim_mac_close_rank(C.int(handle)) {
			case 0:
				content = append(content, handle)
			case 1:
				shell = append(shell, handle)
			default:
				return fmt.Errorf("cef: shutdown cannot classify live handle %d", handle)
			}
		}
		h.log.Info("cef.shutdown.close_order", "module", moduleBrowser, "receipt", true,
			"content_handles", content, "shell_handles", shell, "thread_id", h.threadID)
		return nil
	}); err != nil {
		return fmt.Errorf("cef: shutdown close ordering unavailable: %w", err)
	}
	closeHandle := func(handle Handle) error {
		if err := h.Close(ctx, handle); err != nil {
			h.log.Warn("cef.shutdown.close_failed", "module", moduleBrowser, "receipt", true,
				"handle", handle, "error", err, "cef_shutdown_called", false,
				"cause", "page_close_not_completed_operator_declined_or_prompt_open", "effect", "quit_cancelled")
			return fmt.Errorf("cef: before-close receipt missing for handle %d: %w", handle, err)
		}
		return nil
	}
	for _, handle := range content {
		if err := closeHandle(handle); err != nil {
			return err
		}
	}
	// Page windows are children of the shell window: each must report
	// on_window_destroyed before the shell closes or CEF shuts down.
	if err := h.waitPageWindowsDestroyed(ctx); err != nil {
		return fmt.Errorf("cef: page windows not destroyed before native shutdown: %w", err)
	}
	for _, handle := range shell {
		if err := closeHandle(handle); err != nil {
			return err
		}
	}
	// Native CEF shutdown is irreversible once entered. Observe its actual
	// return before retiring dispatch, even if the caller's deadline expires.
	if err := h.Do(func() error {
		if err := ctx.Err(); err != nil {
			return beforeStartError(err)
		}
		h.mu.Lock()
		remaining := len(h.handles)
		h.mu.Unlock()
		if remaining != 0 {
			return fmt.Errorf("cef: %d browser handles remain before CEF shutdown", remaining)
		}
		loop := activeMainThread.Load()
		if err := loop.validateEngine(h); err != nil {
			return err
		}
		h.log.Info("cef.shutdown.native_started", "module", moduleBrowser,
			"receipt", true, "thread_id", h.threadID)
		h.pump.starve.beginTeardown("native_shutdown")
		C.shim_shutdown()
		loop.markEngineRetired()
		h.log.Info("cef.shutdown.native_returned", "module", moduleBrowser,
			"receipt", true, "thread_id", h.threadID)
		return nil
	}); err != nil {
		h.log.Error("cef.shutdown.shim_shutdown_failed", "module", moduleBrowser, "receipt", true, "error", err)
		return fmt.Errorf("cef: native shutdown dispatch failed: %w", err)
	}
	h.stopOnce.Do(func() { close(h.stopCh) })
	// Once native shutdown returns, retain its owner until the loop retires
	// dispatch. A caller deadline cannot make a half-retired host reusable.
	<-h.doneCh
	clearActiveHost(h)
	retireHostShellBinding(h)
	parentPID := uint32(os.Getpid())
	check, err := waitForCEFChildProcesses(ctx, parentPID)
	attrs := []any{"module", moduleBrowser, "receipt", true,
		"scope", "direct_children_after_native_shutdown", "parent_pid", parentPID,
		"status", check.Status, "orphan_children", check.Final.Live, "zombies", check.Final.Zombies,
		"settle_ms", check.SettleMS, "scans", check.Scans, "first", check.First, "final", check.Final}
	// As on Linux: a live helper after the window, or an unreadable process
	// table, is a WARN naming pids and roles. Zombies are exited helpers that
	// launchd reaps with this process; the status names them at INFO.
	if err != nil {
		h.log.Warn("cef.shutdown.process_check", append(attrs, "error", err)...)
	} else {
		h.log.Info("cef.shutdown.process_check", attrs...)
	}
	return nil
}
