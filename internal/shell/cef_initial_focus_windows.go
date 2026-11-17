//go:build windows

package shell

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/statewatch"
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
	// Subscribe before reading the foreground, so an activation between the
	// read and the wait is still received.
	activated, stopObserving, err := a.host.ObserveWindowActivation()
	if err != nil {
		return fmt.Errorf("shell: initial focus cannot observe window activation: %w", err)
	}
	if s.isForeground() {
		stopObserving()
		return s.FocusCEFShell(ctx)
	}
	a.focusMu.Lock()
	if a.pendingInitialFocus {
		a.focusMu.Unlock()
		stopObserving()
		return nil
	}
	a.pendingInitialFocus = true
	a.focusMu.Unlock()
	s.logReceipt("shell.cef.initial_focus.deferred", "shell_handle", a.shellHandle,
		"reason", "top_level_not_foreground")
	// The CEF Views window delegate reports activation; the wait runs on each
	// one until the shell is focused or shuts down.
	go s.awaitInitialCEFForeground(ctx, a, activated, stopObserving)
	return nil
}

func (s *Shell) isForeground() bool {
	foreground, _, _ := procGetForegroundWindow.Call()
	return foreground == uintptr(s.hwnd)
}

func (s *Shell) awaitInitialCEFForeground(ctx context.Context, a *cefAttachment, activated <-chan struct{}, stopObserving func()) {
	defer stopObserving()
	defer func() {
		a.focusMu.Lock()
		a.pendingInitialFocus = false
		a.focusMu.Unlock()
	}()
	initialFocusWait{
		activated:      activated,
		done:           s.done,
		foreground:     s.isForeground,
		contentVisible: a.contentVisible.Load,
		focus:          s.FocusCEFShell,
		receipt:        s.logReceipt,
		retry:          statewatch.Backoff{First: initialFocusRetryFirst, Max: initialFocusRetryMax},
	}.run(ctx)
}
