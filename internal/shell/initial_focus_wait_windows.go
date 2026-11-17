//go:build windows

package shell

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// A focus request refused after an activation is retried after
// initialFocusRetryFirst, doubling up to initialFocusRetryMax while it keeps
// failing and the window stays foreground.
const (
	initialFocusRetryFirst = 100 * time.Millisecond
	initialFocusRetryMax   = 2 * time.Second
)

// initialFocusWait waits for the first activation of a top-level window that
// started behind another window, then focuses the shell. It reads nothing while
// nothing is activated: each activation is one foreground check, and its only
// timer is the retry of a refused focus, armed only while that retry is pending.
type initialFocusWait struct {
	activated      <-chan struct{} // receives after each activation of the top-level window
	done           <-chan struct{} // the shell is shutting down
	foreground     func() bool     // is the top-level window foreground now
	contentVisible func() bool     // the browser surface is showing, so the shell keeps its hands off focus
	focus          func(context.Context) error
	receipt        func(message string, args ...any)
	retry          statewatch.Backoff
}

func (w initialFocusWait) run(ctx context.Context) {
	var retry statewatch.Alarm
	defer retry.Stop()
	for {
		why := "window_activated"
		select {
		case <-ctx.Done():
			return
		case <-w.done:
			return
		case <-w.activated:
			retry.Stop()
			w.retry.Reset()
		case <-retry.C():
			retry.Fired()
			why = "focus_retry"
		}
		if !w.foreground() {
			// Another window took the foreground first; the next activation of
			// this one tries again.
			w.receipt("shell.cef.initial_focus.not_foreground", "trigger", why)
			continue
		}
		if w.contentVisible() {
			w.receipt("shell.cef.initial_focus.skipped", "reason", "browser_surface_visible")
			return
		}
		focusCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := w.focus(focusCtx)
		cancel()
		if err == nil {
			return
		}
		after := w.retry.Next()
		retry.After(after)
		w.receipt("shell.cef.initial_focus.retry_pending", "cause_type", fmt.Sprintf("%T", err),
			"trigger", why, "retry_after_ms", after.Milliseconds())
	}
}
