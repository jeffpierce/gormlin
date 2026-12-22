package main

import (
	"runtime"
	"slices"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
)

// publishedPageText is what one state post or reply tells the shell window to
// draw of its pages: their permission requests, popup rows and dialogs. seq
// numbers it for the shell's report (gormlin.browser.secure_text.v1).
type publishedPageText struct {
	prompts []bridge.BrowserPagePermission
	popups  []bridge.BrowserPopup
	dialogs []bridge.BrowserJSDialog
	seq     uint64
}

// publishPageTextLocked checks protection, builds the text and takes its
// number under the one lock the native release uses, so the window cannot go
// back into screen capture between the check and the post. Caller holds b.mu.
func (b *browserWiring) publishPageTextLocked() publishedPageText {
	var out publishedPageText
	out.seq = b.secure.captureText.Publish(func() bool {
		out.prompts = b.publishedPromptsLocked(slices.Concat(b.pageAccess.prompts, b.pageAccess.recoveries))
		out.popups = make([]bridge.BrowserPopup, 0, len(b.pageAccess.popups))
		for _, p := range b.pageAccess.popups {
			out.popups = append(out.popups, b.publishedPopupLocked(p))
		}
		out.dialogs = b.jsDialogsLocked()
		return b.secureTextShownLocked(out)
	})
	return out
}

// secureTextShownLocked reports whether the shell draws a secure page's text
// from page: a dialog, a permission request, or what it shows of the tab on
// stage (the address, the popups it opened). The shell marks the same three
// (browserSecureText.ts). Caller holds b.mu.
func (b *browserWiring) secureTextShownLocked(page publishedPageText) bool {
	active := b.activeTabLocked()
	return slices.ContainsFunc(page.dialogs, func(d bridge.BrowserJSDialog) bool { return d.Secure }) ||
		slices.ContainsFunc(page.prompts, func(p bridge.BrowserPagePermission) bool { return p.Secure }) ||
		(securecapture.Gated(runtime.GOOS) && active != nil && active.Secure && !b.identityHeldLocked(active))
}
