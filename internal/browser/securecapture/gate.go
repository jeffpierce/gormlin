package securecapture

import (
	"context"
	"log/slog"
	"sort"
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
	// Confirmed: the top-level window's protection was just proven for Handle
	// (Windows), so text held back until then may now be shown.
	Confirmed bool
}

// Gate turns native observations into decisions, receipts and changes.
//
// Logging follows one rule: one cause pages once. Each cause a surface fails
// for logs one ERROR; the same cause again logs DEBUG, even after another
// cause came between; protected again logs INFO once and clears them all. The
// top-level window is one surface whichever secure tab is on it, since its
// cause is the window's. On Windows a failure withholds the content
// (browser.secure.capture_withheld). On macOS the content shows as before and
// the failure is browser.secure.capture_request_failed; a request that was
// read back is browser.secure.capture_requested, requested_not_proven, never
// "excluded".
type Gate struct {
	goos   string
	log    *slog.Logger
	notify func(Change)

	mu       sync.Mutex
	paged    map[surfaceKey]map[string]bool // causes paged per surface since it was last protected
	withheld map[surfaceKey]bool            // tabs whose content is withheld now
	// confirmed is the tab whose last show on the top-level window was read
	// back as excluded (Windows), 0 when none: the window's protection is
	// proven for that tab until another show, a failure or a release.
	confirmed int
}

// surfaceKey names one surface: the top-level window has handle 0.
type surfaceKey struct {
	surface Surface
	handle  int
}

// NewGate makes a gate for goos. notify, when not nil, hears each Change; it is
// called without the gate's lock held and must not block. A Change is a nudge:
// Withheld is the state to read, since a nudge can be missed.
func NewGate(goos string, log *slog.Logger, notify func(Change)) *Gate {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Gate{goos: goos, log: log, notify: notify,
		paged: map[surfaceKey]map[string]bool{}, withheld: map[surfaceKey]bool{}}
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
	if !Requests(g.goos) {
		return d
	}
	pk, hk := pagedKey(o), contentKey(o)
	args := []any{"module", "browser", "receipt", true, "surface", o.Surface.String(),
		"handle", o.Handle, "browser_id", o.BrowserID, "os", g.goos, "window_found", o.WindowFound,
		"applied", o.Applied, "os_readback", o.Readback, "native_error", o.NativeError,
		"capture_exclusion", d.Protection}

	g.mu.Lock()
	paged := g.paged[pk]
	var change *Change
	level := slog.LevelDebug
	msg := "browser.secure.capture_protected"
	if d.Protection == ProtectionRequested {
		msg = "browser.secure.capture_requested"
	}
	if o.Surface == SurfaceTopLevel {
		if d.Cause == "" && d.Protection == ProtectionExcluded {
			if g.confirmed != o.Handle {
				g.confirmed = o.Handle
				change = &Change{Surface: o.Surface, Handle: o.Handle, BrowserID: o.BrowserID, Confirmed: true}
			}
		} else {
			g.confirmed = 0
		}
	}
	if d.Cause == "" {
		if len(paged) > 0 {
			delete(g.paged, pk)
			level = slog.LevelInfo
			args = append(args, "recovered_from", sortedCauses(paged))
		}
		if g.withheld[hk] {
			delete(g.withheld, hk)
			change = &Change{Surface: o.Surface, Handle: o.Handle, BrowserID: o.BrowserID,
				Confirmed: change != nil && change.Confirmed}
		}
		args = append(args, "effect", "secure_content_shown")
	} else {
		if paged == nil {
			paged = map[string]bool{}
			g.paged[pk] = paged
		}
		if paged[d.Cause] {
			args = append(args, "repeat", true)
		} else {
			paged[d.Cause] = true
			level = slog.LevelError
		}
		if d.Show {
			msg = "browser.secure.capture_request_failed"
			args = append(args, "cause", d.Cause, "effect", "secure_content_shown_capture_protection_not_requested")
		} else {
			msg = "browser.secure.capture_withheld"
			if o.Surface == SurfacePopupWindow || !g.withheld[hk] {
				if o.Surface != SurfacePopupWindow {
					g.withheld[hk] = true
				}
				change = &Change{Surface: o.Surface, Handle: o.Handle, BrowserID: o.BrowserID,
					Withheld: true, Message: WithheldMessage, Cause: d.Cause}
			}
			args = append(args, "cause", d.Cause, "effect", "secure_content_not_shown")
		}
	}
	g.mu.Unlock()

	g.log.Log(context.Background(), level, msg, args...)
	if change != nil && g.notify != nil {
		g.notify(*change)
	}
	return d
}

func sortedCauses(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

// DevToolsNotOpened writes the receipt for a secure page's DevTools that was
// not opened (DevToolsOpens) and tells the operator. handle is the secure tab
// (for a secure popup, the tab that opened it); command is Chrome's command id.
// Not opening it is the design on this platform, so it is a receipt, not a page.
func (g *Gate) DevToolsNotOpened(handle, browserID, command int) {
	g.log.Info("browser.secure.devtools_not_opened", "module", "browser", "receipt", true,
		"surface", SurfaceDevTools.String(), "handle", handle, "browser_id", browserID,
		"os", g.goos, "chrome_command", command, "cause", CauseDevToolsNotGated,
		"effect", "devtools_not_opened")
	if g.notify != nil {
		g.notify(Change{Surface: SurfaceDevTools, Handle: handle, BrowserID: browserID,
			Withheld: true, Message: DevToolsWithheldMessage, Cause: CauseDevToolsNotGated})
	}
}

// Withheld reports whether handle's secure content is withheld now.
func (g *Gate) Withheld(handle int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.withheld[surfaceKey{surface: SurfacePageWindow, handle: handle}]
}

// Confirmed reports whether handle's page text may be put on screen now. On
// Windows that needs proof: the tab's last show on the top-level window read
// the exclusion back as on, and nothing since (another show, a failure, or
// the exclusion released) has taken it away. A missing result is not proof.
// Elsewhere nothing is withheld on a read-back (macOS shows as before; Linux
// has no exclusion), so it is always true.
func (g *Gate) Confirmed(handle int) bool {
	if !Gated(g.goos) {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return handle != 0 && g.confirmed == handle &&
		!g.withheld[surfaceKey{surface: SurfacePageWindow, handle: handle}]
}

// Released records that the top-level window's exclusion was turned off: no
// tab's protection is proven until the next show reads it back again.
func (g *Gate) Released() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.confirmed = 0
}

// Forget drops what the gate keeps about handle, a tab that closed.
func (g *Gate) Forget(handle int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.confirmed == handle {
		g.confirmed = 0
	}
	delete(g.withheld, surfaceKey{surface: SurfacePageWindow, handle: handle})
	delete(g.paged, surfaceKey{surface: SurfacePageWindow, handle: handle})
	delete(g.paged, surfaceKey{surface: SurfacePopupWindow, handle: handle})
}
