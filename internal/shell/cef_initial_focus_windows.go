//go:build windows

package shell

import (
	"context"
	"fmt"
	"time"
)

// FocusInitialCEFShell waits for the native top-level window to become
// foreground. CEF child creation happens during startup before that native
// activation, so an immediate focus request would be refused by Windows.
func (s *Shell) FocusInitialCEFShell(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s {
		return s.FocusCEFShell(ctx)
	}
	if a.contentVisible.Load() {
		s.logReceipt("shell.cef.initial_focus.skipped", "reason", "browser_surface_visible")
		return nil
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	if foreground == uintptr(s.hwnd) {
		return s.FocusCEFShell(ctx)
	}
	a.focusMu.Lock()
	if a.pendingInitialFocus {
		a.focusMu.Unlock()
		return nil
	}
	a.pendingInitialFocus = true
	a.focusMu.Unlock()
	s.logReceipt("shell.cef.initial_focus.deferred", "shell_handle", a.shellHandle,
		"reason", "top_level_not_foreground")
	// A CEF Views window has no Gormlin WndProc/WM_ACTIVATE callback. Observe
	// foreground ownership until the first activation or shell shutdown.
	go s.awaitInitialCEFForeground(ctx, a)
	return nil
}

func (s *Shell) awaitInitialCEFForeground(ctx context.Context, a *cefAttachment) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	defer func() {
		a.focusMu.Lock()
		a.pendingInitialFocus = false
		a.focusMu.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-ticker.C:
		}
		foreground, _, _ := procGetForegroundWindow.Call()
		if foreground != uintptr(s.hwnd) {
			continue
		}
		if a.contentVisible.Load() {
			s.logReceipt("shell.cef.initial_focus.skipped", "reason", "browser_surface_visible")
			return
		}
		focusCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := s.FocusCEFShell(focusCtx)
		cancel()
		if err == nil {
			return
		}
		s.logReceipt("shell.cef.initial_focus.retry_pending", "cause_type", fmt.Sprintf("%T", err))
	}
}
