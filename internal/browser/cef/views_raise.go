//go:build windows || darwin || linux

package cef

/*
#include "shim_views_raise.h"
*/
import "C"

import "fmt"

// RaiseReport is what the shim found, and what it had to do, when it brought
// the application window forward.
type RaiseReport struct {
	WasActive         bool // the window was already the active one
	WasMinimized      bool // it was minimized and came back to its previous size
	WasHidden         bool // it (or the application, on macOS) was hidden and was shown
	ForegroundRefused bool // Windows refused the foreground switch and flashes the taskbar instead
}

// RaiseWindow brings the application window forward without changing its
// size state (shim_views_raise.h): maximized and full-screen windows stay so,
// a minimized one returns to the size it had. Activation can complete after
// this returns; WindowActive reads the result.
func (h *Host) RaiseWindow() (RaiseReport, error) {
	var report RaiseReport
	err := h.Do(func() error {
		bits := int(C.shim_views_window_raise())
		if bits&int(C.SHIM_RAISE_LIVE) == 0 {
			return fmt.Errorf("%w: raise", ErrWindowActionUnavailable)
		}
		report = RaiseReport{
			WasActive:         bits&int(C.SHIM_RAISE_WAS_ACTIVE) != 0,
			WasMinimized:      bits&int(C.SHIM_RAISE_WAS_MINIMIZED) != 0,
			WasHidden:         bits&int(C.SHIM_RAISE_WAS_HIDDEN) != 0,
			ForegroundRefused: bits&int(C.SHIM_RAISE_FOREGROUND_REFUSED) != 0,
		}
		h.log.Info("cef.views.window.raise", "module", moduleBrowser, "receipt", true,
			"was_active", report.WasActive, "was_minimized", report.WasMinimized,
			"was_hidden", report.WasHidden, "foreground_refused", report.ForegroundRefused)
		return nil
	})
	return report, err
}

// WindowActive reads whether the application window is the active window
// (macOS: the application is active and its window is on screen).
func (h *Host) WindowActive() (bool, error) {
	var active bool
	err := h.Do(func() error {
		switch C.shim_views_window_active() {
		case 1:
			active = true
		case 0:
			active = false
		default:
			return fmt.Errorf("%w: active readback", ErrWindowActionUnavailable)
		}
		return nil
	})
	return active, err
}
