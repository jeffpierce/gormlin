package securecapture

import (
	"context"
	"log/slog"
	"sync"
)

// Change is a secure surface going from shown to withheld or back. For a page
// (top-level or page window) Handle is the secure tab; for a popup it is the
// tab that opened it, and a withheld popup is never shown, so it has no way
// back.
type Change struct {
	Surface   Surface
	Handle    int
	BrowserID int
	Withheld  bool
	// Message is WithheldMessage when Withheld, else "".
	Message string
	// Cause is the Decide cause when Withheld, else "".
	Cause string
}

// Gate turns native observations into decisions, receipts and changes.
//
// Logging follows one rule: one cause pages once. A surface that is withheld
// logs one ERROR for its cause; the same cause again logs DEBUG; a different
// cause logs a new ERROR; shown again logs INFO. The top-level window is one
// surface whichever secure tab is on it, since its cause is the window's.
type Gate struct {
	goos   string
	log    *slog.Logger
	notify func(Change)

	mu       sync.Mutex
	paged    map[surfaceKey]string // the cause last paged per surface
	withheld map[surfaceKey]bool   // tabs whose content is withheld now
}

// surfaceKey names one surface: the top-level window has handle 0.
type surfaceKey struct {
	surface Surface
	handle  int
}

// NewGate makes a gate for goos. notify, when not nil, hears each Change; it is
// called without the gate's lock held and must not block.
func NewGate(goos string, log *slog.Logger, notify func(Change)) *Gate {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Gate{goos: goos, log: log, notify: notify,
		paged: map[surfaceKey]string{}, withheld: map[surfaceKey]bool{}}
}

// pagedKey is the surface a cause pages for: the top-level window is one
// surface whichever secure tab is on it.
func pagedKey(o Observation) surfaceKey {
	if o.Surface == SurfaceTopLevel {
		return surfaceKey{surface: SurfaceTopLevel}
	}
	return surfaceKey{surface: o.Surface, handle: o.Handle}
}

// contentKey is the tab whose content a page surface carries, whichever
// window carries it; a popup is keyed by the tab that opened it.
func contentKey(o Observation) surfaceKey {
	if o.Surface == SurfaceTopLevel || o.Surface == SurfacePageWindow {
		return surfaceKey{surface: SurfacePageWindow, handle: o.Handle}
	}
	return surfaceKey{surface: o.Surface, handle: o.Handle}
}

// Observe decides o, writes its receipt and reports any change. It answers
// from memory and never blocks: the native gate calls it on the UI thread.
func (g *Gate) Observe(o Observation) Decision {
	d := Decide(g.goos, o)
	if !Gated(g.goos) {
		return d
	}
	pk, hk := pagedKey(o), contentKey(o)
	args := []any{"module", "browser", "receipt", true, "surface", o.Surface.String(),
		"handle", o.Handle, "browser_id", o.BrowserID, "os", g.goos, "window_found", o.WindowFound,
		"applied", o.Applied, "os_readback", o.Readback, "native_error", o.NativeError}

	g.mu.Lock()
	previous, wasPaged := g.paged[pk]
	var change *Change
	level, msg := slog.LevelDebug, "browser.secure.capture_protected"
	if d.Show {
		if wasPaged {
			delete(g.paged, pk)
			level = slog.LevelInfo
			args = append(args, "recovered_from", previous)
		}
		if g.withheld[hk] {
			delete(g.withheld, hk)
			change = &Change{Surface: o.Surface, Handle: o.Handle, BrowserID: o.BrowserID}
		}
		args = append(args, "capture_exclusion", "excluded", "effect", "secure_content_shown")
	} else {
		msg = "browser.secure.capture_withheld"
		if !wasPaged || previous != d.Cause {
			g.paged[pk] = d.Cause
			level = slog.LevelError
		} else {
			args = append(args, "repeat", true)
		}
		if o.Surface == SurfacePopupWindow || !g.withheld[hk] {
			if o.Surface != SurfacePopupWindow {
				g.withheld[hk] = true
			}
			change = &Change{Surface: o.Surface, Handle: o.Handle, BrowserID: o.BrowserID,
				Withheld: true, Message: WithheldMessage, Cause: d.Cause}
		}
		args = append(args, "capture_exclusion", "failed", "cause", d.Cause, "effect", "secure_content_not_shown")
	}
	g.mu.Unlock()

	g.log.Log(context.Background(), level, msg, args...)
	if change != nil && g.notify != nil {
		g.notify(*change)
	}
	return d
}

// Withheld reports whether handle's secure content is withheld now.
func (g *Gate) Withheld(handle int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.withheld[surfaceKey{surface: SurfacePageWindow, handle: handle}]
}

// Forget drops what the gate keeps about handle, a tab that closed.
func (g *Gate) Forget(handle int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.withheld, surfaceKey{surface: SurfacePageWindow, handle: handle})
	delete(g.paged, surfaceKey{surface: SurfacePageWindow, handle: handle})
	delete(g.paged, surfaceKey{surface: SurfacePopupWindow, handle: handle})
}
