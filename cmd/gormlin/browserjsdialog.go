package main

import (
	"context"
	"errors"
	"strconv"
	"time"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Page JavaScript dialogs (alert, confirm, prompt, beforeunload). The shim holds
// CEF's callback; the dialog waits here until the operator (the shell's modal)
// or the owning agent (browser handle_dialog) answers it, or CEF resets it
// (navigation, renderer gone, tab closed). One definition of the wire:
// seam.BrowserJSDialog.
const (
	maxJSDialogs       = 32 // the shim table holds the same
	maxJSDialogMessage = 2000
	maxJSDialogDefault = 1000
)

type pendingJSDialog struct {
	dialogID uint64
	handle   cef.Handle
	dialog   bridge.BrowserJSDialog
	raised   time.Time
	secure   bool
	popupID  int // the popup that asks, by native browser id; 0 for the tab itself
}

func clipRunes(s string, limit int) (string, bool) {
	r := []rune(s)
	if len(r) <= limit {
		return s, false
	}
	return string(r[:limit]), true
}

func (b *browserWiring) observeJSDialog(ev cef.Event) {
	req := ev.JSDialog
	origin, ok := canonicalPageOrigin(req.Origin)
	b.mu.Lock()
	tab := b.tabs[ev.Handle]
	tabID, secure, active := "", req.Secure, false
	if tab != nil {
		tabID, secure, active = tab.ID, req.Secure || tab.Secure, ev.Handle == b.activeHandle
	}
	if !ok && tab != nil { // beforeunload carries no origin: the tab's own page
		page := tab.URL
		if req.PopupID != 0 { // a popup's own page, never its opener's
			page = ""
			if popup := b.popupLocked(int64(req.PopupID)); popup != nil {
				page = popup.URL
			}
		}
		origin, ok = canonicalPageOrigin(page)
	}
	full := len(b.pageAccess.dialogs) >= maxJSDialogs
	withheld := secure && b.dialogPageWithheldLocked(ev.Handle, req.PopupID)
	closeCause := ""
	if withheld && req.Kind == cef.JSDialogBeforeUnload && !req.Reload {
		closeCause = b.withheldCloseCauseLocked(ev.Handle)
		if req.PopupID != 0 {
			closeCause = b.withheldPopupCloseCauseLocked(req)
		}
	}
	b.mu.Unlock()
	if secure && req.Kind == cef.JSDialogBeforeUnload && b.secureSignOutForcesLeave() {
		// Sign-out is closing the secure session: a page may not keep it open by asking.
		b.forceSecureLeave(req.DialogID, ev.Handle)
		return
	}
	if closeCause != "" { // the operator is closing a page they cannot see: that is the answer
		b.logWithheldAnswer(req.DialogID, ev.Handle, req.PopupID, tabID, string(req.Kind), closeCause, true, b.respondJSDialog(req.DialogID, true, ""))
		return
	}
	if !ok {
		origin = "" // about:blank, file: and other host-less origins
	}
	// A secure page that is not shown because its window could not be kept
	// out of screen capture gets no dialog on screen either: it is dismissed.
	if full || req.Kind == "" || withheld {
		cause := "no_tab_to_anchor"
		if full {
			cause = "too_many_pending"
		} else if req.Kind == "" {
			cause = "unknown_dialog_kind"
		} else if withheld {
			cause = "secure_page_not_shown_capture_unprotected"
		}
		err := b.respondJSDialog(req.DialogID, false, "")
		args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", req.DialogID, "handle", ev.Handle,
			"popup_browser_id", req.PopupID, "operator_close", req.OperatorClose, "kind", string(req.Kind), "origin", origin, "decision", "refused", "source", "automatic", "cause", cause}
		if err != nil {
			b.log.Warn("browser js dialog answer failed", append(args, "error", err.Error())...)
			return
		}
		b.log.Info("browser js dialog decided", args...)
		return
	}
	message, clipped := clipRunes(req.Message, maxJSDialogMessage)
	defaultText, _ := clipRunes(req.DefaultText, maxJSDialogDefault)
	truncated := clipped || req.MessageUnits > len(utf16.Encode([]rune(req.Message)))
	dialog := bridge.BrowserJSDialog{ID: strconv.FormatUint(req.DialogID, 10), TabID: tabID, Kind: seam.BrowserJSDialogKind(req.Kind),
		Origin: origin, Message: message, Truncated: truncated, DefaultText: defaultText, Popup: req.Popup, Reload: req.Reload}
	b.mu.Lock()
	b.pageAccess.dialogs = append(b.pageAccess.dialogs, pendingJSDialog{dialogID: req.DialogID, handle: ev.Handle,
		dialog: dialog, raised: time.Now(), secure: secure, popupID: req.PopupID})
	b.mu.Unlock()
	// The message is page content. Keep its actual text in the operator-facing dialog,
	// but never copy it into diagnostics, including when browser debug is enabled.
	b.log.Info("browser js dialog raised", "module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", req.DialogID,
		"tab_id", tabID, "kind", string(req.Kind), "origin", origin, "popup", req.Popup, "popup_browser_id", req.PopupID, "operator_close", req.OperatorClose, "reload", req.Reload,
		"tab_active", active, "secure", secure, "message_units", req.MessageUnits, "truncated", truncated,
		"routes", "operator_modal_or_agent_handle_dialog")
	b.postState()
	b.startBrowserSettlement(func() { // a close prompt on a background tab brings that tab forward first
		b.mu.Lock()
		closing := b.shuttingDown
		b.mu.Unlock()
		selected := b.closePromptRaised(req.DialogID, ev.Handle, tabID, dialog, active)
		b.focusShellForDialog(req.DialogID, ev.Handle, closing || tabID == "" || selected)
		b.answerWithheldDialogs(ev.Handle) // showing the tab for its prompt may have withheld it
	})
}

// resetJSDialog drops a dialog CEF cancelled or whose tab closed.
func (b *browserWiring) resetJSDialog(ev cef.Event) {
	gone, removed := b.removeJSDialog(ev.JSDialog.DialogID)
	if !removed {
		return
	}
	b.releaseFinalHomePrompt(gone.handle, gone.dialogID)
	b.log.Info("browser js dialog reset", "module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", gone.dialogID,
		"tab_id", gone.dialog.TabID, "kind", string(gone.dialog.Kind), "origin", gone.dialog.Origin,
		"cause", ev.JSDialog.ResetCause, "waited_ms", time.Since(gone.raised).Milliseconds())
	if !b.browserWindowRetiring() { // a quit still asking the pages shows the change
		b.postState()
	}
}

func (b *browserWiring) removeJSDialog(id uint64) (pendingJSDialog, bool) {
	gone, removed, last := b.dropJSDialog(id)
	if removed && last && b.adapter != nil {
		ctx := cef.WithAdditionalInputGuard(context.Background(), func() error {
			b.mu.Lock()
			defer b.mu.Unlock()
			for _, d := range b.pageAccess.dialogs {
				if d.handle == gone.handle {
					return errors.New("another dialog retains page input")
				}
			}
			return nil
		})
		applied, err := b.adapter.host.SetPageInputContext(ctx, gone.handle, true)
		b.log.Debug("browser js dialog page input", "module", string(seam.ModuleBrowser), "dialog_id", id,
			"page_input", "on", "applied", applied, "error", err)
	}
	return gone, removed
}

// dropJSDialog removes the dialog; last says no other dialog waits on its tab.
func (b *browserWiring) dropJSDialog(id uint64) (gone pendingJSDialog, removed, last bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	kept := b.pageAccess.dialogs[:0]
	for _, d := range b.pageAccess.dialogs {
		if d.dialogID == id {
			removed, gone = true, d
			continue
		}
		kept = append(kept, d)
	}
	b.pageAccess.dialogs = kept
	last = removed
	for _, d := range kept {
		if d.handle == gone.handle {
			last = false
		}
	}
	return gone, removed, last
}

// publishJSDialogsLocked checks protection and reserves the text sequence under
// the same lock the native release uses. Caller holds b.mu.
func (b *browserWiring) publishJSDialogsLocked() ([]bridge.BrowserJSDialog, uint64) {
	var dialogs []bridge.BrowserJSDialog
	seq := b.secure.captureText.Publish(func() bool {
		dialogs = b.jsDialogsLocked()
		return secureTextShown(dialogs) || b.securePopupPromptShownLocked()
	})
	return dialogs, seq
}

// jsDialogsLocked is the pending dialogs for a post or reply. A secure page's
// dialog is left out while that page is withheld from the screen (its window
// could not be kept out of screen capture), and shows again with the page.
// Until the page's protection is proven (captureConfirmedHandleLocked) its
// dialog carries no page text, only that it waits: a missing result is not
// proof. Each post reads the gate again, so the text follows once it is.
// Caller holds b.mu.
func (b *browserWiring) jsDialogsLocked() []bridge.BrowserJSDialog {
	out := make([]bridge.BrowserJSDialog, 0, len(b.pageAccess.dialogs))
	for _, d := range b.pageAccess.dialogs {
		if d.secure && (b.secureSignOutForcesLeave() || b.dialogPageWithheldLocked(d.handle, d.popupID)) {
			continue
		}
		if d.secure && d.popupID != 0 {
			out = append(out, b.publishedSecurePopupDialogLocked(d))
			continue
		}
		if d.secure && (!b.captureConfirmedHandleLocked(d.handle) || b.jsDialogBehindLocked(d.dialog)) {
			out = append(out, protectionPendingDialog(d.dialog))
			continue
		}
		dialog := d.dialog
		dialog.Secure = d.secure
		out = append(out, dialog)
	}
	return out
}

// jsDialogBehindLocked reports whether the shell shows dialog only as a mark
// on its tab: the dialog of a tab that is open but not active, other than a
// Leave/Stay question, which the shell shows while the window closes. A secure
// page's text never goes out for such a dialog, so leaving a secure tab takes
// its text off screen and lets the window back into screen capture
// (browsersecure_capture.go). Caller holds b.mu.
func (b *browserWiring) jsDialogBehindLocked(dialog bridge.BrowserJSDialog) bool {
	return dialog.Kind != seam.BrowserJSDialogBeforeUnload && dialog.TabID != b.activeTabID &&
		b.tabByIDLocked(dialog.TabID) != nil
}

// secureTextShown reports whether dialogs carry a secure page's own text.
func secureTextShown(dialogs []bridge.BrowserJSDialog) bool {
	for _, d := range dialogs {
		if d.Secure {
			return true
		}
	}
	return false
}

// protectionPendingDialog is dialog without anything the page wrote: no
// message, default text or origin, and ProtectionPending set so the shell
// shows generic words instead.
func protectionPendingDialog(dialog bridge.BrowserJSDialog) bridge.BrowserJSDialog {
	dialog.Message, dialog.DefaultText, dialog.Origin, dialog.Truncated = "", "", "", false
	dialog.ProtectionPending = true
	return dialog
}
