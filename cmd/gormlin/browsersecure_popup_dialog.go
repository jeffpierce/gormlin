package main

import (
	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A secure popup's page is in the popup's own window, so whether it can be seen
// is that window's protection, never its opener tab's. Its dialogs and its row
// in the popup list are drawn in the shell window, though, so page text goes
// out only when that window is proven protected as well.

// popupWithheldLocked reports whether the popup with this native browser id is
// kept off screen. Caller holds b.mu.
func (b *browserWiring) popupWithheldLocked(id int) bool {
	return b.adapter != nil && b.adapter.host != nil && b.adapter.host.SecurePopupWithheld(id)
}

// popupProtectedLocked reports whether that popup's own window is proven out of
// screen capture. No host to ask is not proof. Caller holds b.mu.
func (b *browserWiring) popupProtectedLocked(id int) bool {
	return b.adapter != nil && b.adapter.host != nil && b.adapter.host.SecurePopupProtected(id)
}

// dialogPageWithheldLocked reports whether the page that raised d is kept off
// screen, by the window that shows it. Caller holds b.mu.
func (b *browserWiring) dialogPageWithheldLocked(handle cef.Handle, popupID int) bool {
	if popupID != 0 {
		return b.popupWithheldLocked(popupID)
	}
	return b.captureWithheldHandleLocked(handle)
}

// withheldPopupCloseCauseLocked says how the operator is closing a popup they
// cannot see. "" when they are not: a navigation or the page itself is asking,
// even if the opener tab is closing. Caller holds b.mu.
func (b *browserWiring) withheldPopupCloseCauseLocked(req cef.JSDialogRequest) string {
	if b.shuttingDown || b.quitAsking() {
		return "application_closing"
	}
	if req.OperatorClose {
		return "operator_closed_popup"
	}
	return ""
}

// publishedSecurePopupDialogLocked is a secure popup's dialog for the shell.
// While the shell window is not proven protected a Leave/Stay question goes out
// without the page's text, still answerable, since the operator sees the popup;
// any other dialog waits, because its text is the question. Caller holds b.mu.
func (b *browserWiring) publishedSecurePopupDialogLocked(d pendingJSDialog) bridge.BrowserJSDialog {
	if !b.popupProtectedLocked(d.popupID) {
		return protectionPendingDialog(d.dialog)
	}
	dialog := d.dialog
	if b.adapter.host.SecureCaptureTopLevelConfirmed() && !b.jsDialogBehindLocked(dialog) {
		dialog.Secure = true
		return dialog
	}
	dialog = protectionPendingDialog(dialog)
	dialog.ProtectionPending = dialog.Kind != seam.BrowserJSDialogBeforeUnload
	return dialog
}
