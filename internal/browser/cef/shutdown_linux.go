//go:build linux

package cef

/*
#cgo CFLAGS: -std=c11 -D_GNU_SOURCE
#cgo pkg-config: x11 xext
#include "shim.h"
int shim_linux_close_rank(int handle);
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"sort"
)

// Shutdown closes every live browser in dependency order and requires each
// BeforeClose receipt before calling cef_shutdown on the owner thread.
func (h *Host) Shutdown(ctx context.Context) error {
	if h == nil {
		return ErrHostClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-h.doneCh:
		return nil
	default:
	}
	h.shutdownMu.Lock()
	defer h.shutdownMu.Unlock()
	select {
	case <-h.doneCh:
		return nil
	default:
	}
	if err := h.beginShutdownAdmission(); err != nil {
		return err
	}
	irreversible := false
	defer func() {
		if !irreversible {
			h.reopenShutdownAdmission()
		}
	}()
	var content, shell []Handle
	if err := h.doDuringShutdown(ctx, func() error {
		h.mu.Lock()
		live := make([]Handle, 0, len(h.handles))
		for handle := range h.handles {
			live = append(live, handle)
		}
		h.mu.Unlock()
		sort.Slice(live, func(i, j int) bool { return live[i] < live[j] })
		for _, handle := range live {
			switch C.shim_linux_close_rank(C.int(handle)) {
			case 0:
				content = append(content, handle)
			case 1:
				shell = append(shell, handle)
			default:
				return fmt.Errorf("cef: shutdown cannot classify live handle %d", handle)
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("cef: shutdown close ordering unavailable: %w", err)
	}
	for _, handle := range append(content, shell...) {
		if err := h.Close(ctx, handle); err != nil {
			h.log.Warn("cef.shutdown.close_failed", "module", moduleBrowser,
				"handle", handle, "error", err, "cef_shutdown_called", false,
				"cause", "page_close_not_completed_operator_declined_or_prompt_open", "effect", "quit_cancelled")
			return fmt.Errorf("cef: before-close receipt missing for handle %d: %w", handle, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("cef: native shutdown cancelled before dispatch: %w", err)
	}
	if err := h.doDuringShutdown(context.Background(), func() error {
		if err := ctx.Err(); err != nil {
			return beforeStartError(err)
		}
		h.mu.Lock()
		remaining := len(h.handles)
		h.mu.Unlock()
		if remaining != 0 {
			h.log.Error("cef.shutdown.live_handles_remain", "module", moduleBrowser,
				"live_handles", remaining, "cef_shutdown_called", false)
			return fmt.Errorf("cef: %d browser handles remain before CEF shutdown", remaining)
		}
		loop := activeMainThread.Load()
		if err := loop.validateEngine(h); err != nil {
			return err
		}
		h.log.Info("cef.shutdown.native_started", "module", moduleBrowser,
			"receipt", true, "thread_id", h.threadID)
		irreversible = true
		h.pump.starve.beginTeardown("native_shutdown")
		C.shim_shutdown()
		loop.markEngineRetired()
		h.log.Info("cef.shutdown.native_returned", "module", moduleBrowser,
			"receipt", true, "thread_id", h.threadID)
		return nil
	}); err != nil {
		h.log.Error("cef.shutdown.shim_shutdown_failed", "module", moduleBrowser,
			"error", err, "cef_shutdown_called", false)
		return fmt.Errorf("cef: native shutdown dispatch failed: %w", err)
	}
	h.stopOnce.Do(func() { close(h.stopCh) })
	<-h.doneCh
	clearActiveHost(h)
	retireHostShellBinding(h)
	parentPID := uint32(os.Getpid())
	check, err := waitForCEFChildProcesses(ctx, parentPID)
	if err != nil {
		h.log.Warn("cef.shutdown.process_check", "module", moduleBrowser, "receipt", true,
			"scope", "direct_children_after_native_shutdown", "parent_pid", parentPID,
			"post_host_exit_observed", false, "status", check.Status,
			"first", check.First, "final", check.Final, "error", err)
	} else {
		h.log.Info("cef.shutdown.process_check", "module", moduleBrowser, "receipt", true,
			"scope", "direct_children_after_native_shutdown", "parent_pid", parentPID,
			"post_host_exit_observed", false, "status", check.Status,
			"first", check.First, "final", check.Final)
	}
	return nil
}
