//go:build linux

package computeruse

import (
	"slices"
	"time"

	"github.com/jezek/xgb/xproto"
)

const (
	windowSettleWait = 1500 * time.Millisecond
	windowSettleStep = 25 * time.Millisecond
	// _NET_MOVERESIZE_WINDOW flags: static gravity (x,y name the client area,
	// matching Window.Bounds), per-field validity bits, source = pager/tool.
	mrGravityStatic = 10
	mrX, mrY        = 1 << 8, 1 << 9
	mrW, mrH        = 1 << 10, 1 << 11
	mrSourceTool    = 2 << 12
)

func (x *x11) requireSupported(name string) *linuxFail {
	supported, f := x.longs(x.root, "_NET_SUPPORTED")
	if f != nil {
		return f
	}
	a, f := x.atom(name)
	if f != nil {
		return f
	}
	if !slices.Contains(supported, uint32(a)) {
		return fail("linux_ewmh_request_unsupported", "the window manager does not list %s in _NET_SUPPORTED", name)
	}
	return nil
}

// refuseIfNotAllowed turns an absent entry in _NET_WM_ALLOWED_ACTIONS into the
// typed refusal. When the window manager publishes no list for the window there
// is no pre-check and the readback is the authority.
func (x *x11) refuseIfNotAllowed(w xproto.Window, action, cause, what string) *linuxFail {
	list, f := x.longs(w, "_NET_WM_ALLOWED_ACTIONS")
	if f != nil || list == nil {
		return f
	}
	a, f := x.atom(action)
	if f != nil {
		return f
	}
	if !slices.Contains(list, uint32(a)) {
		return fail(cause, "the window manager does not allow this window to %s (%s not in _NET_WM_ALLOWED_ACTIONS)", what, action)
	}
	return nil
}

// refuseIfFixedSize refuses on WM_NORMAL_HINTS min size == max size.
func (x *x11) refuseIfFixedSize(w xproto.Window, cause string) *linuxFail {
	hints, f := x.longs(w, "WM_NORMAL_HINTS")
	if f != nil || len(hints) < 9 {
		return f
	}
	const pMin, pMax = 1 << 4, 1 << 5
	if hints[0]&pMin != 0 && hints[0]&pMax != 0 && hints[5] == hints[7] && hints[6] == hints[8] {
		return fail(cause, "the window declares a fixed size (WM_NORMAL_HINTS min == max == %dx%d)", hints[5], hints[6])
	}
	return nil
}

func (x *x11) setState(w xproto.Window, add bool, names ...string) *linuxFail {
	if f := x.requireSupported("_NET_WM_STATE"); f != nil {
		return f
	}
	data := []uint32{0, 0, 0, 2}
	if add {
		data[0] = 1
	}
	for i, n := range names {
		a, f := x.atom(n)
		if f != nil {
			return f
		}
		data[1+i] = uint32(a)
	}
	return x.rootMessage(w, "_NET_WM_STATE", data...)
}

func (x *x11) activate(w xproto.Window) *linuxFail {
	if f := x.requireSupported("_NET_ACTIVE_WINDOW"); f != nil {
		return f
	}
	return x.rootMessage(w, "_NET_ACTIVE_WINDOW", 2)
}

func (x *x11) minimize(w xproto.Window) *linuxFail {
	return x.rootMessage(w, "WM_CHANGE_STATE", 3)
}

// moveResize places the client area at (px,py) with size pw x ph. Static gravity
// names the outer edge of the client's own X border, so the border width
// (xterm has one) is subtracted from the position.
func (x *x11) moveResize(w xproto.Window, px, py, pw, ph int) *linuxFail {
	geo, err := xproto.GetGeometry(x.c, xproto.Drawable(w)).Reply()
	if err != nil {
		return fail("window_stale_or_invalid", "window %d is gone: %v", w, err)
	}
	px, py = px-int(geo.BorderWidth), py-int(geo.BorderWidth)
	if f := x.requireSupported("_NET_MOVERESIZE_WINDOW"); f != nil {
		return f
	}
	return x.rootMessage(w, "_NET_MOVERESIZE_WINDOW", mrGravityStatic|mrSourceTool|mrX|mrY|mrW|mrH, uint32(int32(px)), uint32(int32(py)), uint32(pw), uint32(ph))
}

// settle polls the window until done(window) holds and two consecutive readings
// agree (a window manager reports the new state before it finishes moving or
// resizing the window), or the settle wait passes. It returns the last reading
// either way; the shared verdict judges it.
func (x *x11) settle(w xproto.Window, done func(Window) bool) (Window, bool, *linuxFail) {
	deadline := time.Now().Add(windowSettleWait)
	var previous *Window
	for {
		win, t, f := x.windowInfo(w)
		if f != nil {
			return Window{}, false, f
		}
		if (done(win) && previous != nil && *previous == win) || time.Now().After(deadline) {
			return win, t, nil
		}
		previous = &win
		time.Sleep(windowSettleStep)
	}
}

func linuxWindowAction(req Request) Response {
	if req.ExpectedBounds == nil {
		return Response{Cause: "expected_bounds_required"}
	}
	x, f := openX11()
	if f != nil {
		return f.response()
	}
	defer x.close()
	if f = x.requireEWMH(); f != nil {
		return f.response()
	}
	w, f := parseWindowID(req.WindowID)
	if f != nil {
		return f.response()
	}
	before, _, f := x.windowInfo(w)
	if f != nil {
		return f.response()
	}
	if before.Bounds != *req.ExpectedBounds {
		linuxTrace("window %d bounds %+v differ from observed %+v", w, before.Bounds, *req.ExpectedBounds)
		return Response{Cause: "window_geometry_changed", Message: "the window moved or resized since it was observed; observe it again"}
	}
	if f = x.applyWindowAction(w, req, before); f != nil {
		return f.response()
	}
	after, truncated, f := x.settle(w, func(win Window) bool { return reached(req, win) })
	if f != nil {
		f.effect = true
		return f.response()
	}
	linuxTrace("window %d %s: before state=%s %+v after state=%s %+v", w, req.Action, before.State, before.Bounds, after.State, after.Bounds)
	return Response{OK: true, EffectPossible: true, Window: &after, Truncated: truncated}
}

func reached(req Request, win Window) bool {
	switch req.Action {
	case "window_minimize":
		return win.State == "minimized"
	case "window_maximize":
		return win.State == "maximized"
	case "window_restore":
		return win.State == "normal"
	case "window_move":
		return win.State == "normal" && win.Bounds.X == req.X && win.Bounds.Y == req.Y
	case "window_resize":
		return win.State == "normal" && win.Bounds.Width == req.Width && win.Bounds.Height == req.Height
	}
	return false
}

// possibly marks a failure raised after a request may have reached the window
// manager as possibly effective; nil stays nil.
func possibly(f *linuxFail) *linuxFail {
	if f != nil {
		f.effect = true
	}
	return f
}

func (x *x11) applyWindowAction(w xproto.Window, req Request, before Window) *linuxFail {
	switch req.Action {
	case "window_minimize":
		if f := x.refuseIfNotAllowed(w, "_NET_WM_ACTION_MINIMIZE", "window_not_minimizable", "minimize"); f != nil || before.State == "minimized" {
			return f
		}
		return possibly(x.minimize(w))
	case "window_maximize":
		for _, a := range []string{"_NET_WM_ACTION_MAXIMIZE_HORZ", "_NET_WM_ACTION_MAXIMIZE_VERT"} {
			if f := x.refuseIfNotAllowed(w, a, "window_not_maximizable", "maximize"); f != nil {
				return f
			}
		}
		if f := x.refuseIfFixedSize(w, "window_not_maximizable"); f != nil || before.State == "maximized" {
			return f
		}
		if before.State == "minimized" {
			if f := x.activate(w); f != nil {
				return possibly(f)
			}
		}
		return possibly(x.setState(w, true, "_NET_WM_STATE_MAXIMIZED_VERT", "_NET_WM_STATE_MAXIMIZED_HORZ"))
	case "window_restore":
		return x.restore(w, before)
	case "window_move", "window_resize":
		switch before.State {
		case "minimized":
			return fail("window_minimized", "the window is minimized; restore it before %s", req.Action)
		case "maximized", "fullscreen":
			return fail("window_maximized", "the window is %s; restore it before %s", before.State, req.Action)
		}
		if req.Action == "window_move" {
			if f := x.refuseIfNotAllowed(w, "_NET_WM_ACTION_MOVE", "window_not_movable", "move"); f != nil {
				return f
			}
			return possibly(x.moveResize(w, req.X, req.Y, before.Bounds.Width, before.Bounds.Height))
		}
		if f := x.refuseIfNotAllowed(w, "_NET_WM_ACTION_RESIZE", "window_not_resizable", "resize"); f != nil {
			return f
		}
		if f := x.refuseIfFixedSize(w, "window_not_resizable"); f != nil {
			return f
		}
		return possibly(x.moveResize(w, before.Bounds.X, before.Bounds.Y, req.Width, req.Height))
	}
	return fail("unsupported_action", "window action %s", req.Action)
}

// restore leaves minimized, then clears maximized or fullscreen, so the window
// ends in the normal state whichever it started in.
func (x *x11) restore(w xproto.Window, before Window) *linuxFail {
	if before.State == "minimized" {
		if f := x.activate(w); f != nil {
			return possibly(f)
		}
		if _, _, f := x.settle(w, func(win Window) bool { return win.State != "minimized" }); f != nil {
			return possibly(f)
		}
	}
	now, _, f := x.windowInfo(w)
	if f != nil {
		return possibly(f)
	}
	switch now.State {
	case "maximized":
		return possibly(x.setState(w, false, "_NET_WM_STATE_MAXIMIZED_VERT", "_NET_WM_STATE_MAXIMIZED_HORZ"))
	case "fullscreen":
		return possibly(x.setState(w, false, "_NET_WM_STATE_FULLSCREEN"))
	}
	return nil
}
