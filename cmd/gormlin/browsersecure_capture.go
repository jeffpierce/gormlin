package main

import (
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// observeSecureCapture takes the native show gate's change for one secure
// surface, off the UI thread. The gate itself withheld the content and logged
// the cause. A tab's withheld state is read from the gate each time the state
// is posted (captureWithheldLocked), so this is only a nudge to post; a popup
// that was never shown, or a DevTools window not opened, leaves a notice on
// the tab it belongs to.
func (b *browserWiring) observeSecureCapture(c securecapture.Change) {
	if c.Surface == securecapture.SurfacePopupWindow || c.Surface == securecapture.SurfaceDevTools {
		if c.Withheld {
			b.postSecureNotice(securecapture.NoticeCode, c.Message, cef.Handle(c.Handle))
		}
		return
	}
	b.postState()
}

// captureWithheldLocked is the sentence the page shows in place of tab's
// content while the gate withholds it, "" when it is shown. Caller holds b.mu.
func (b *browserWiring) captureWithheldLocked(tab *browserTabState) string {
	if tab == nil || !tab.Secure || !b.captureWithheldHandleLocked(tab.Handle) {
		return ""
	}
	return securecapture.WithheldMessage
}

// captureConfirmedHandleLocked reports whether handle's page text may be put
// on screen now: on Windows only once its show read the exclusion back as on.
// Caller holds b.mu.
func (b *browserWiring) captureConfirmedHandleLocked(handle cef.Handle) bool {
	return b.adapter != nil && b.adapter.host != nil && b.adapter.host.SecureCaptureConfirmed(handle)
}

// captureWithheldHandleLocked reports whether handle's secure content is
// withheld now. Caller holds b.mu.
func (b *browserWiring) captureWithheldHandleLocked(handle cef.Handle) bool {
	return b.adapter != nil && b.adapter.host != nil && b.adapter.host.SecureCaptureWithheld(handle)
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
	if !s.captureText.Clear() {
		// A secure page's dialog text may still be on screen: the shell has
		// not yet reported painting a state without it. Its report starts
		// this again (SecureTextRendered).
		b.log.Debug("browser.secure.capture_exclusion", "module", string(seam.ModuleBrowser), "surface", "top_level_window",
			"secure_active", false, "active_tab_id", tabID, "capture_exclusion", "kept_until_secure_text_off_screen")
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
	// Off, or not known to be on: no secure tab's protection is proven until
	// its next show reads the exclusion back.
	b.adapter.host.SecureCaptureReleased()
	if err != nil {
		b.log.Warn("browser.secure.capture_exclusion", append(args, "effect", "window_stays_out_of_screen_capture", "capture_exclusion", "failed", "error", err)...)
		return
	}
	b.log.Info("browser.secure.capture_exclusion", append(args, "capture_exclusion", state)...)
}

// SecureTextRendered takes the shell's report that it painted state post seq
// with no secure page's dialog text on screen
// (gormlin.browser.secure_text.v1). When that is what the exclusion was
// waiting for, the window may go back into screen capture.
func (b *browserWiring) SecureTextRendered(seq uint64) {
	if !b.secure.captureText.Rendered(seq) || !secureCaptureWholeWindow || b.adapter == nil {
		return
	}
	b.startBrowserSettlement(b.applyCaptureExclusion)
}
