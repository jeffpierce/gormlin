package main

import (
	"runtime"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A secure page's permission request names its site in the shell window, so it
// follows the rule of that page's dialogs: the window that shows the page must
// be proven protected (the tab's, or a popup's own), and so must the shell
// window that draws the request.

// publishedSecurePromptLocked is a secure page's request for the shell, and
// why it is not shown as it is. nil: it waits. Behind another tab the shell
// only counts it, so it goes out without the site or what it asks for, which
// lets the window back into screen capture. Caller holds b.mu.
func (b *browserWiring) publishedSecurePromptLocked(p pendingPagePrompt) (*bridge.BrowserPagePermission, string) {
	out := p.prompt
	tab, active := b.tabByIDLocked(out.TabID), b.activeTabLocked()
	switch {
	case !securecapture.Gated(runtime.GOOS):
		if b.identityHeldLocked(tab) {
			return nil, "tab_identity_held"
		}
		return &out, ""
	case p.popupID != 0 && b.popupWithheldLocked(p.popupID):
		return nil, "popup_withheld"
	case p.popupID != 0 && !b.popupProtectedLocked(p.popupID):
		return nil, "popup_protection_not_confirmed_yet"
	case p.popupID == 0 && b.identityHeldLocked(tab):
		return nil, "tab_identity_held"
	case tab != nil && out.TabID != b.activeTabID:
		out.Origin, out.Permissions, out.App, out.RecoveryDetail = "", []string{}, "", ""
		return &out, "tab_not_active"
	case tab == nil && (active == nil || !active.Secure):
		// The shell draws a closed tab's request over any tab; over a normal
		// one it would keep the window out of screen capture.
		return nil, "tab_closed"
	case !b.adapter.host.SecureCaptureTopLevelConfirmed():
		return nil, "shell_window_not_protected"
	}
	out.Secure = true
	return &out, ""
}

// logSecurePromptLocked writes one receipt each time that cause changes.
// Caller holds b.mu.
func (b *browserWiring) logSecurePromptLocked(p pendingPagePrompt, cause string) {
	was := b.pageAccess.promptHeld[p.requestID]
	if was == cause || b.log == nil {
		return
	}
	effect := "request_not_shown"
	if cause == "" {
		cause, effect = "page_and_shell_window_protected", "request_shown"
	}
	b.log.Info("browser.secure.permission_request", "module", string(seam.ModuleBrowser), "receipt", true,
		"request_id", p.requestID, "tab_id", p.prompt.TabID, "popup_browser_id", p.popupID, "cause", cause, "effect", effect)
}
