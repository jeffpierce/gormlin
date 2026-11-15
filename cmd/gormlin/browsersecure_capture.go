package main

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcileCaptureExclusion keeps the top-level window out of screen capture
// exactly while the active tab is secure, where the whole window is the unit
// of exclusion (secureCaptureWholeWindow). postState reports the active tab's
// flag; the change runs off the caller, and each change re-reads the latest.
func (b *browserWiring) reconcileCaptureExclusion(secureActive bool) {
	if !secureCaptureWholeWindow {
		return // each secure page's own window is excluded at creation
	}
	b.secure.mu.Lock()
	same := b.secure.captureOn == secureActive // the window starts shared
	b.secure.mu.Unlock()
	if !same && b.adapter != nil {
		b.startBrowserSettlement(b.applyCaptureExclusion)
	}
}

func (b *browserWiring) applyCaptureExclusion() {
	s := &b.secure
	s.captureMu.Lock()
	defer s.captureMu.Unlock()
	b.mu.Lock()
	tab := b.activeTabLocked()
	want := tab != nil && tab.Secure && !b.shuttingDown
	tabID := b.activeTabID
	b.mu.Unlock()
	s.mu.Lock()
	same := s.captureOn == want
	s.mu.Unlock()
	if same {
		return
	}
	state, readback, err := b.adapter.host.SetCaptureExclusion(want)
	// Recorded even on failure: one receipt per change, never a retry storm.
	s.mu.Lock()
	s.captureOn = want
	s.mu.Unlock()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "surface", "top_level_window",
		"secure_active", want, "active_tab_id", tabID, "os_readback", readback}
	if err != nil {
		b.log.Warn("browser.secure.capture_exclusion", append(args, "effect", "secure_window_may_appear_in_screen_capture", "capture_exclusion", "failed", "error", err)...)
		return
	}
	b.log.Info("browser.secure.capture_exclusion", append(args, "capture_exclusion", state)...)
}
