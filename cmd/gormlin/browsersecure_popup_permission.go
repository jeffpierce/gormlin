package main

import (
	"runtime"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A secure popup's permission request follows the rule of its dialogs
// (browsersecure_popup_dialog.go): the popup's own window must be proven
// protected, and so must the shell window that draws the request.

// publishedPopupPromptLocked is a secure popup's request for the shell, and
// why it is not shown as it is. nil: it waits. Behind another tab the shell
// only counts it, so it goes out without the site or what it asks for, which
// lets the window back into screen capture. Caller holds b.mu.
func (b *browserWiring) publishedPopupPromptLocked(p pendingPagePrompt) (*bridge.BrowserPagePermission, string) {
	out := p.prompt
	switch {
	case !securecapture.Gated(runtime.GOOS):
		if b.identityHeldLocked(b.tabByIDLocked(out.TabID)) {
			return nil, "opener_identity_held"
		}
		return &out, ""
	case b.popupWithheldLocked(p.popupID):
		return nil, "popup_withheld"
	case !b.popupProtectedLocked(p.popupID):
		return nil, "popup_protection_not_confirmed_yet"
	case out.TabID != b.activeTabID && b.tabByIDLocked(out.TabID) != nil:
		out.Origin, out.Permissions, out.App, out.RecoveryDetail = "", []string{}, "", ""
		return &out, "opener_tab_not_active"
	case !b.adapter.host.SecureCaptureTopLevelConfirmed():
		return nil, "shell_window_not_protected"
	}
	return &out, ""
}

// logPopupPromptLocked writes one receipt each time that cause changes.
// Caller holds b.mu.
func (b *browserWiring) logPopupPromptLocked(p pendingPagePrompt, cause string) {
	was := b.pageAccess.promptHeld[p.requestID]
	if was == cause || b.log == nil {
		return
	}
	effect := "request_not_shown"
	if cause == "" {
		cause, effect = "popup_and_shell_window_protected", "request_shown"
	}
	b.log.Info("browser.secure.popup_permission", "module", string(seam.ModuleBrowser), "receipt", true,
		"request_id", p.requestID, "tab_id", p.prompt.TabID, "popup_browser_id", p.popupID, "cause", cause, "effect", effect)
}

// securePopupPromptShownLocked reports whether a secure popup's request goes
// out in full now, on a system that withholds. Caller holds b.mu.
func (b *browserWiring) securePopupPromptShownLocked() bool {
	if !securecapture.Gated(runtime.GOOS) {
		return false
	}
	for _, list := range [][]pendingPagePrompt{b.pageAccess.prompts, b.pageAccess.recoveries} {
		for _, p := range list {
			if p.profile.Secure && p.popupID != 0 {
				if _, cause := b.publishedPopupPromptLocked(p); cause == "" {
					return true
				}
			}
		}
	}
	return false
}
