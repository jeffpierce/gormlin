//go:build linux

package computeruse

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jezek/xgb/xproto"
)

const (
	maxLinuxWindows = 256
	maxLinuxText    = 512
)

// parseWindowID turns a window id from a prior `windows` listing back into an X
// window. Anything else is a stale or foreign id, refused before any X request.
func parseWindowID(id string) (xproto.Window, *linuxFail) {
	n, err := strconv.ParseUint(id, 10, 32)
	if err != nil || n == 0 {
		return 0, fail("window_stale_or_invalid", "window id %q is not an X11 window id from a windows listing", id)
	}
	return xproto.Window(n), nil
}

func clip(s string) (string, bool) {
	if len(s) <= maxLinuxText {
		return s, false
	}
	cut := maxLinuxText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// stateOf reads the EWMH/ICCCM show state: minimized (hidden or iconic),
// fullscreen, maximized (both axes), otherwise normal.
func (x *x11) stateOf(w xproto.Window) (string, *linuxFail) {
	states, f := x.longs(w, "_NET_WM_STATE")
	if f != nil {
		return "", f
	}
	has := func(name string) bool {
		a, f2 := x.atom(name)
		return f2 == nil && slices.Contains(states, uint32(a))
	}
	wm, f := x.longs(w, "WM_STATE")
	if f != nil {
		return "", f
	}
	switch {
	case has("_NET_WM_STATE_HIDDEN") || (len(wm) > 0 && wm[0] == 3):
		return "minimized", nil
	case has("_NET_WM_STATE_FULLSCREEN"):
		return "fullscreen", nil
	case has("_NET_WM_STATE_MAXIMIZED_VERT") && has("_NET_WM_STATE_MAXIMIZED_HORZ"):
		return "maximized", nil
	}
	return "normal", nil
}

// windowInfo reads one client window. Bounds are the client area in root
// coordinates: the same space AT-SPI element extents and pointer input use.
func (x *x11) windowInfo(w xproto.Window) (Window, bool, *linuxFail) {
	geo, err := xproto.GetGeometry(x.c, xproto.Drawable(w)).Reply()
	if err != nil {
		return Window{}, false, fail("window_stale_or_invalid", "window %d is gone: %v", w, err)
	}
	origin, err := xproto.TranslateCoordinates(x.c, w, x.root, 0, 0).Reply()
	if err != nil {
		return Window{}, false, fail("window_stale_or_invalid", "window %d cannot be placed on the screen: %v", w, err)
	}
	state, f := x.stateOf(w)
	if f != nil {
		return Window{}, false, f
	}
	title, f := x.text(w, "_NET_WM_NAME")
	if f != nil {
		return Window{}, false, f
	}
	if title == "" {
		if title, f = x.text(w, "WM_NAME"); f != nil {
			return Window{}, false, f
		}
	}
	class, f := x.text(w, "WM_CLASS")
	if f != nil {
		return Window{}, false, f
	}
	app := class
	if parts := strings.Split(class, "\x00"); len(parts) > 1 {
		app = parts[1]
	}
	pid, f := x.longs(w, "_NET_WM_PID")
	if f != nil {
		return Window{}, false, f
	}
	win := Window{ID: strconv.FormatUint(uint64(w), 10), State: state, Bounds: Rect{X: int(origin.DstX), Y: int(origin.DstY), Width: int(geo.Width), Height: int(geo.Height)}}
	if len(pid) > 0 {
		win.ProcessID = pid[0]
	}
	var t1, t2 bool
	win.Title, t1 = clip(title)
	win.App, t2 = clip(app)
	return win, t1 || t2, nil
}

func (x *x11) viewable(w xproto.Window) (bool, *linuxFail) {
	attrs, err := xproto.GetWindowAttributes(x.c, w).Reply()
	if err != nil {
		return false, fail("window_stale_or_invalid", "window %d is gone: %v", w, err)
	}
	return attrs.MapState == xproto.MapStateViewable, nil
}

// listedWindow reports whether a client belongs in the window list: a normal
// top-level window, not a dock, desktop or transient popup.
func (x *x11) listedWindow(w xproto.Window) (bool, *linuxFail) {
	types, f := x.longs(w, "_NET_WM_WINDOW_TYPE")
	if f != nil || len(types) == 0 {
		return f == nil, f
	}
	for _, name := range []string{"_NET_WM_WINDOW_TYPE_NORMAL", "_NET_WM_WINDOW_TYPE_DIALOG", "_NET_WM_WINDOW_TYPE_UTILITY"} {
		a, f := x.atom(name)
		if f != nil {
			return false, f
		}
		if slices.Contains(types, uint32(a)) {
			return true, nil
		}
	}
	return false, nil
}

// stacking returns managed clients top-most first.
func (x *x11) stacking() ([]xproto.Window, *linuxFail) {
	if f := x.requireEWMH(); f != nil {
		return nil, f
	}
	ids, f := x.longs(x.root, "_NET_CLIENT_LIST_STACKING")
	if f != nil {
		return nil, f
	}
	if ids == nil {
		return nil, fail("linux_ewmh_unavailable", "the window manager does not publish _NET_CLIENT_LIST_STACKING")
	}
	out := make([]xproto.Window, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		out = append(out, xproto.Window(ids[i]))
	}
	return out, nil
}

func linuxListWindows() Response {
	x, f := openX11()
	if f != nil {
		return f.response()
	}
	defer x.close()
	ids, f := x.stacking()
	if f != nil {
		return f.response()
	}
	var out []Window
	truncated := false
	for _, id := range ids {
		if len(out) >= maxLinuxWindows {
			truncated = true
			break
		}
		listed, f := x.listedWindow(id)
		if f != nil {
			return f.response()
		}
		if !listed {
			continue
		}
		win, t, f := x.windowInfo(id)
		if f != nil {
			linuxTrace("window %d vanished during listing: %s", id, f.cause)
			continue
		}
		if win.State != "minimized" {
			if ok, f := x.viewable(id); f != nil || !ok {
				linuxTrace("window %d skipped: not viewable and not minimized", id)
				continue
			}
		}
		truncated = truncated || t
		out = append(out, win)
	}
	linuxTrace("listed %d windows (stacking=%d)", len(out), len(ids))
	return Response{OK: true, Windows: out, Truncated: truncated}
}

// linuxValidate returns the live window for an id, or window_stale_or_invalid.
func linuxValidate(id string) Response {
	x, f := openX11()
	if f != nil {
		return f.response()
	}
	defer x.close()
	w, f := parseWindowID(id)
	if f != nil {
		return f.response()
	}
	win, t, f := x.windowInfo(w)
	if f != nil {
		return f.response()
	}
	return Response{OK: true, Window: &win, Truncated: t}
}
