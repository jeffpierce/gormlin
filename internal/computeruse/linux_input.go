//go:build linux

package computeruse

import (
	"slices"
	"time"

	"github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

const (
	evKeyPress, evKeyRelease   = 2, 3
	evButtonPress, evButtonRel = 4, 5
	evMotion                   = 6
	foregroundWait             = 1500 * time.Millisecond
	dragSteps                  = 10
)

func (x *x11) fake(kind, detail byte, px, py int) *linuxFail {
	if err := xtest.FakeInputChecked(x.c, kind, detail, 0, x.root, int16(px), int16(py), 0).Check(); err != nil {
		return fail("x11_input_failed", "XTest fake input type %d detail %d: %v", kind, detail, err)
	}
	return nil
}

// target validates the window against the bounds the model observed, then
// brings it to the foreground and confirms _NET_ACTIVE_WINDOW names it.
func (x *x11) target(req Request) (xproto.Window, Window, *linuxFail) {
	w, f := parseWindowID(req.WindowID)
	if f != nil {
		return 0, Window{}, f
	}
	win, _, f := x.windowInfo(w)
	if f != nil {
		return 0, Window{}, f
	}
	if win.State == "minimized" {
		return 0, Window{}, fail("window_minimized", "the window is minimized; restore it before sending input")
	}
	if req.ExpectedBounds == nil {
		return 0, Window{}, fail("expected_bounds_required", "input needs the observed window bounds")
	}
	if win.Bounds != *req.ExpectedBounds {
		return 0, Window{}, fail("window_geometry_changed", "the window moved or resized since it was observed (now %+v, observed %+v)", win.Bounds, *req.ExpectedBounds)
	}
	if f = x.requireEWMH(); f != nil {
		return 0, Window{}, f
	}
	if f = x.activate(w); f != nil {
		return 0, Window{}, f
	}
	deadline := time.Now().Add(foregroundWait)
	for {
		active, f := x.longs(x.root, "_NET_ACTIVE_WINDOW")
		if f != nil {
			return 0, Window{}, f
		}
		if len(active) > 0 && xproto.Window(active[0]) == w {
			return w, win, nil
		}
		if time.Now().After(deadline) {
			return 0, Window{}, fail("target_foreground_failed", "the window manager did not make window %d the active window (active=%v)", w, active)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// requireTopmost refuses a pointer point that another window covers.
func (x *x11) requireTopmost(w xproto.Window, px, py int) *linuxFail {
	order, f := x.stacking()
	if f != nil {
		return f
	}
	for _, id := range order {
		ok, f := x.viewable(id)
		if f != nil || !ok {
			continue
		}
		info, _, f := x.windowInfo(id)
		if f != nil {
			continue
		}
		b := info.Bounds
		if px >= b.X && px < b.X+b.Width && py >= b.Y && py < b.Y+b.Height {
			if id == w {
				return nil
			}
			return fail("target_window_covered", "window %q (%d) covers screen point (%d,%d) above the target", info.Title, id, px, py)
		}
	}
	return fail("coordinate_outside_window", "no window contains screen point (%d,%d)", px, py)
}

func buttonCode(name string, action string) byte {
	if action == "right_click" {
		return 3
	}
	switch name {
	case "middle":
		return 2
	case "right":
		return 3
	}
	return 1
}

func linuxInput(req Request) Response {
	x, f := openX11()
	if f != nil {
		return f.response()
	}
	defer x.close()
	if err := xtest.Init(x.c); err != nil {
		return fail("linux_xtest_unavailable", "the X server has no XTest extension, so input cannot be injected: %v", err).response()
	}
	switch req.Action {
	case "release_input":
		return x.releaseInput(req)
	case "activate":
		if req.ExpectedBounds == nil {
			w, f := parseWindowID(req.WindowID)
			if f == nil {
				f = x.activate(w)
			}
			if f != nil {
				return f.response()
			}
			return Response{OK: true, EffectPossible: true}
		}
	}
	w, win, f := x.target(req)
	if f != nil {
		return f.response()
	}
	if req.Action == "activate" {
		return Response{OK: true, EffectPossible: true}
	}
	if f = x.act(w, win, req); f != nil {
		linuxTrace("input %s on window %d failed: %s", req.Action, w, f.cause)
		return f.response()
	}
	linuxTrace("input %s delivered to window %d", req.Action, w)
	return Response{OK: true, EffectPossible: true}
}

func (x *x11) point(w xproto.Window, win Window, lx, ly int, outside string) (int, int, *linuxFail) {
	b := win.Bounds
	if lx < 0 || ly < 0 || lx >= b.Width || ly >= b.Height {
		return 0, 0, fail(outside, "window-local point (%d,%d) is outside the %dx%d window", lx, ly, b.Width, b.Height)
	}
	px, py := b.X+lx, b.Y+ly
	return px, py, x.requireTopmost(w, px, py)
}

func (x *x11) act(w xproto.Window, win Window, req Request) *linuxFail {
	switch req.Action {
	case "type_text":
		return x.typeText(req.Text)
	case "key":
		return x.pressChord(req.Key)
	}
	px, py, f := x.point(w, win, req.X, req.Y, "coordinate_outside_window")
	if f != nil {
		return f
	}
	partial := func(kind string, f *linuxFail) *linuxFail {
		if f == nil {
			return nil
		}
		return failEffect("partial_"+kind+"_input", "%s", f.msg)
	}
	button := buttonCode(req.Button, req.Action)
	switch req.Action {
	case "move":
		return possibly(x.fake(evMotion, 0, px, py))
	case "click", "right_click", "double_click":
		if f = x.fake(evMotion, 0, px, py); f != nil {
			return possibly(f)
		}
		clicks := 1
		if req.Action == "double_click" {
			clicks = 2
		}
		for i := 0; i < clicks; i++ {
			if f = partial("mouse", x.fake(evButtonPress, button, px, py)); f != nil {
				return f
			}
			if f = partial("mouse", x.fake(evButtonRel, button, px, py)); f != nil {
				return f
			}
		}
		return x.sync()
	case "drag":
		tx, ty, f := x.point(w, win, req.ToX, req.ToY, "destination_outside_window")
		if f != nil {
			return f
		}
		return x.drag(button, px, py, tx, ty)
	case "scroll":
		if f = x.fake(evMotion, 0, px, py); f != nil {
			return possibly(f)
		}
		return x.scroll(req.DeltaX, req.DeltaY)
	}
	return fail("unsupported_action", "input action %s", req.Action)
}

func (x *x11) drag(button byte, px, py, tx, ty int) *linuxFail {
	if f := x.fake(evMotion, 0, px, py); f != nil {
		return possibly(f)
	}
	if f := x.fake(evButtonPress, button, px, py); f != nil {
		return possibly(f)
	}
	var failure *linuxFail
	for i := 1; i <= dragSteps && failure == nil; i++ {
		failure = x.fake(evMotion, 0, px+(tx-px)*i/dragSteps, py+(ty-py)*i/dragSteps)
	}
	release := x.fake(evButtonRel, button, tx, ty)
	if failure != nil || release != nil {
		return failEffect("partial_drag_input", "drag from (%d,%d) to (%d,%d) did not complete (motion=%v release=%v)", px, py, tx, ty, failure, release)
	}
	return x.sync()
}

// scroll sends wheel button clicks: 4 up, 5 down, 6 left, 7 right. As on
// Windows, a positive delta_y scrolls up and a positive delta_x scrolls right.
func (x *x11) scroll(dx, dy int) *linuxFail {
	click := func(button byte, n int) *linuxFail {
		for i := 0; i < n; i++ {
			if f := x.fake(evButtonPress, button, 0, 0); f != nil {
				return failEffect("partial_scroll_input", "%s", f.msg)
			}
			if f := x.fake(evButtonRel, button, 0, 0); f != nil {
				return failEffect("partial_scroll_input", "%s", f.msg)
			}
		}
		return nil
	}
	steps := []struct {
		button byte
		n      int
	}{{4, max(dy, 0)}, {5, max(-dy, 0)}, {7, max(dx, 0)}, {6, max(-dx, 0)}}
	for _, s := range steps {
		if f := click(s.button, s.n); f != nil {
			return f
		}
	}
	return x.sync()
}

func (x *x11) pressChord(chord string) *linuxFail {
	syms, f := chordKeysyms(chord)
	if f != nil {
		return f
	}
	km, f := x.loadKeymap()
	if f != nil {
		return f
	}
	codes := make([]xproto.Keycode, len(syms))
	for i, s := range syms {
		code, _, ok := km.lookup(s)
		if !ok {
			return fail("unsupported_key", "key %q has no keycode on this keyboard layout", chord)
		}
		codes[i] = code
	}
	escape := slices.Contains(syms, 0xff1b)
	if escape {
		if f = x.markInjecting(true); f != nil {
			return f
		}
	}
	var failure *linuxFail
	for _, c := range codes {
		if failure = x.fake(evKeyPress, byte(c), 0, 0); failure != nil {
			break
		}
	}
	for i := len(codes) - 1; i >= 0; i-- {
		if f := x.fake(evKeyRelease, byte(codes[i]), 0, 0); f != nil && failure == nil {
			failure = f
		}
	}
	if escape {
		if f := x.markInjecting(false); f != nil && failure == nil {
			failure = f
		}
	}
	if failure != nil {
		return failEffect("partial_key_input", "%s", failure.msg)
	}
	return x.sync()
}
