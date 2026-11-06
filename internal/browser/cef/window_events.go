//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

// WindowBounds is the CEF Views top-level rectangle in DIP coordinates.
// LiveResize marks an observation taken while the operator is still dragging
// a window edge (macOS); the gesture's final rectangle follows with it false.
type WindowBounds struct {
	X, Y, W, H int32
	Maximized  bool
	Minimized  bool
	LiveResize bool
}

// WindowClosed is a broadcast receipt from CefWindowDelegate's native
// destruction callback. It does not consume the shell event observer stream.
func (h *Host) WindowClosed() <-chan struct{} { return h.windowClosed }

// WindowBoundsChanged retains only the newest native geometry observation.
func (h *Host) WindowBoundsChanged() <-chan WindowBounds { return h.windowBounds }

// WindowClosing fires when can_close accepts shell retirement. Linux may have
// already drained native content while WindowClosePending was true.
func (h *Host) WindowClosing() <-chan struct{} { return h.windowClosing }

func (h *Host) publishWindowBounds(value WindowBounds) {
	select {
	case h.windowBounds <- value:
	default:
		select {
		case <-h.windowBounds:
		default:
		}
		select {
		case h.windowBounds <- value:
		default:
		}
	}
}

//export goCefWindowClosing
func goCefWindowClosing() {
	h := getActiveHost()
	if h == nil {
		return
	}
	var x, y, width, height C.int
	if C.shim_views_window_bounds(&x, &y, &width, &height) != 0 {
		state := int(C.shim_views_window_state())
		h.publishWindowBounds(WindowBounds{X: int32(x), Y: int32(y), W: int32(width), H: int32(height),
			Maximized: state&8 != 0, Minimized: state&4 != 0})
	}
	// can_close accepted: the shell retires, so owner-thread stalls from here are teardown.
	h.pump.starve.beginTeardown("window_closing")
	h.windowClosingOnce.Do(func() { close(h.windowClosing) })
	h.log.Info("cef.views.window.closing", "module", moduleBrowser, "receipt", true)
}

//export goCefWindowDestroyed
func goCefWindowDestroyed() {
	h := getActiveHost()
	if h == nil {
		return
	}
	h.windowClosedOnce.Do(func() { close(h.windowClosed) })
	h.log.Info("cef.views.window.destroyed", "module", moduleBrowser,
		"receipt", true)
}

//export goCefWindowBoundsChanged
func goCefWindowBoundsChanged(x, y, w, h, maximized, minimized C.int) {
	host := getActiveHost()
	if host == nil {
		return
	}
	value := WindowBounds{X: int32(x), Y: int32(y), W: int32(w), H: int32(h),
		Maximized: maximized != 0, Minimized: minimized != 0, LiveResize: host.windowLiveResize()}
	host.publishWindowBounds(value)
}
