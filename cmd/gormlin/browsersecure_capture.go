package main

import (
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// observeSecureCapture takes the native show gate's change for one secure
// surface. The gate itself withheld the content and logged the cause; this
// shows the operator why. A tab's page carries the sentence until its content
// is shown again; a popup that was never shown leaves a notice on its opener.
func (b *browserWiring) observeSecureCapture(ev cef.Event) {
	c := ev.SecureCapture
	if c.Surface == securecapture.SurfacePopupWindow {
		if c.Withheld {
			b.postSecureNotice(securecapture.NoticeCode, c.Message, ev.Handle)
		}
		return
	}
	message := ""
	if c.Withheld {
		message = c.Message
	}
	b.mu.Lock()
	tab := b.tabs[ev.Handle]
	changed := tab != nil && tab.captureWithheld != message
	if changed {
		tab.captureWithheld = message
	}
	b.mu.Unlock()
	if changed {
		b.postState()
	}
}

// reconcileCaptureExclusion keeps the top-level window out of screen capture
// while the active tab is secure, where the whole window is the unit of
// exclusion (secureCaptureWholeWindow). Turning it on belongs to the native
// show gate, which applies it and reads it back before a secure tab is shown
// (shim_secure_capture_windows.c); this turns it off again once no secure
// content is on stage. postState reports the active tab's flag; the change
// runs off the caller, and each change re-reads the latest.
func (b *browserWiring) reconcileCaptureExclusion(secureActive bool) {
	if !secureCaptureWholeWindow {
		return // each secure page's own window is gated at show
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
	if want {
		// The show gate already applied and read back the exclusion, or kept
		// the tab's content out and said why (browser.secure.capture_withheld).
		s.mu.Lock()
		s.captureOn = true
		s.mu.Unlock()
		return
	}
	state, readback, err := b.adapter.host.SetCaptureExclusion(false)
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "surface", "top_level_window",
		"secure_active", false, "active_tab_id", tabID, "os_readback", readback}
	if err == nil && state == cef.CaptureKeptForSecure {
		// A secure tab's content is still on screen: the window stays out of
		// capture, and the next state change asks again.
		b.log.Debug("browser.secure.capture_exclusion", append(args, "capture_exclusion", state)...)
		return
	}
	// Recorded even on failure: one receipt per change, never a retry storm.
	s.mu.Lock()
	s.captureOn = false
	s.mu.Unlock()
	if err != nil {
		b.log.Warn("browser.secure.capture_exclusion", append(args, "effect", "window_stays_out_of_screen_capture", "capture_exclusion", "failed", "error", err)...)
		return
	}
	b.log.Info("browser.secure.capture_exclusion", append(args, "capture_exclusion", state)...)
}
