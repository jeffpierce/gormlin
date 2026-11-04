package main

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// observePageActivation tells the shell the operator pressed a mouse button
// in, or the system focused, a tab's web page. The page is its own native
// window, so the shell document never sees that input; its open browser
// panels close on this event as they do on a pointer-down in the shell. One
// native observation is one event; it carries the tab and cause only.
func (b *browserWiring) observePageActivation(ev cef.Event) {
	b.mu.Lock()
	tab := b.tabs[ev.Handle]
	tabID, active := "", ev.Handle == b.activeHandle
	if tab != nil {
		tabID = tab.ID
	}
	b.mu.Unlock()
	fields := []any{"module", string(seam.ModuleBrowser), "handle", ev.Handle, "tab_id", tabID,
		"active", active, "cause", ev.PageActivation}
	cause := seam.BrowserPageActivation(ev.PageActivation)
	switch {
	case cause != seam.BrowserPageActivatedPointerDown && cause != seam.BrowserPageActivatedFocus:
		b.log.Warn("browser page activation not published", append(fields, "effect", "page_activation_not_reported", "decision", "unknown_cause")...)
		return
	case tab == nil:
		b.log.Debug("browser page activation not published", append(fields, "decision", "not_a_tab")...)
		return
	case b.router == nil:
		b.log.Debug("browser page activation not published", append(fields, "decision", "shell_bridge_unattached")...)
		return
	}
	if err := b.router.PostBrowserPageActivated(seam.BrowserPageActivatedEvent{TabID: tabID, Cause: cause}); err != nil {
		b.log.Error("browser page activation post failed", append(fields, "error", err.Error())...)
		return
	}
	b.log.Debug("browser page activation published", fields...)
}
