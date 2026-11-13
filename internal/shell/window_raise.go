//go:build windows || darwin || linux

package shell

import (
	"errors"
	"log/slog"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var (
	errRaiseNotActive        = errors.New("the window did not become the active window")
	errRaiseForegroundDenied = errors.New("the foreground switch was refused by Windows; the taskbar button flashes instead")
)

// raiseWait bounds how long Raise reads the active state: macOS and Linux
// activate through the window system, a moment after the request.
const raiseWait = time.Second

// Raise brings the window forward for a second launch, a notification click or
// a link opened from another app. It never changes the window's size state:
// a maximized or full-screen window stays so, a minimized one comes back to the
// size it had, a normal one is only raised and activated. Its one receipt names
// the state before and after and whether the window became active.
func (s *Shell) Raise() error {
	host, err := s.raiseHost()
	if err != nil {
		return s.raiseRefused(WindowStateClosed, err)
	}
	started := time.Now()
	before, _ := s.ReadState()
	report, err := host.RaiseWindow()
	if err != nil {
		after, _ := s.ReadState()
		return s.raiseRefused(after, err)
	}
	active, askedAgain, waitErr := awaitRaised(host, report)
	after, _ := s.ReadState()
	fields := []any{"state_before", string(before), "state_after", string(after),
		"was_active", report.WasActive, "was_minimized", report.WasMinimized, "was_hidden", report.WasHidden,
		"foreground_refused", report.ForegroundRefused, "active_after", active,
		"asked_again_after_restore", askedAgain, "waited_ms", time.Since(started).Milliseconds()}
	if waitErr == nil && active {
		s.logReceipt("shell.window.raise", fields...)
		return nil
	}
	cause := waitErr
	if cause == nil {
		cause = errRaiseNotActive
		if report.ForegroundRefused {
			cause = errRaiseForegroundDenied
		}
	}
	slog.Warn("shell.window.raise", append([]any{seam.LogKeyModule, string(seam.ModuleShell), "receipt", true,
		"effect", "the_window_may_not_have_come_forward", "cause", cause.Error()}, fields...)...)
	return &WindowStateError{Operation: "raise", Observed: after, Cause: cause}
}

// awaitRaised reads the active state until it is set or raiseWait passes. A
// window that was minimized cannot be activated before it is back on screen
// (Linux asks the window manager to restore it), so it is asked once more as
// soon as it is no longer minimized.
func awaitRaised(host *cef.Host, report cef.RaiseReport) (active, askedAgain bool, err error) {
	deadline := time.Now().Add(raiseWait)
	for {
		if active, err = host.WindowActive(); err != nil || active {
			return active, askedAgain, err
		}
		if time.Now().After(deadline) {
			return false, askedAgain, nil
		}
		if report.WasMinimized && !askedAgain {
			if state, stateErr := host.WindowState(); stateErr == nil && !state.Minimized {
				askedAgain = true
				if _, err = host.RaiseWindow(); err != nil {
					return false, askedAgain, err
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *Shell) raiseRefused(observed WindowState, cause error) error {
	slog.Warn("shell.window.raise", seam.LogKeyModule, string(seam.ModuleShell), "receipt", true,
		"effect", "the_window_was_not_brought_forward", "observed_state", string(observed), "cause", cause.Error())
	return &WindowStateError{Operation: "raise", Observed: observed, Cause: cause}
}
