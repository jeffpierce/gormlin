package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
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
		origin, ok = canonicalPageOrigin(tab.URL)
	}
	full := len(b.pageAccess.dialogs) >= maxJSDialogs
	withheld := secure && b.captureWithheldHandleLocked(ev.Handle)
	b.mu.Unlock()
	if secure && req.Kind == cef.JSDialogBeforeUnload && b.secureSignOutForcesLeave() {
		// Sign-out is closing the secure session: a page may not keep it open by asking.
		b.forceSecureLeave(req.DialogID, ev.Handle)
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
			"kind", string(req.Kind), "origin", origin, "decision", "refused", "source", "automatic", "cause", cause}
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
		dialog: dialog, raised: time.Now(), secure: secure})
	b.mu.Unlock()
	// The message is page content. Keep its actual text in the operator-facing dialog,
	// but never copy it into diagnostics, including when browser debug is enabled.
	b.log.Info("browser js dialog raised", "module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", req.DialogID,
		"tab_id", tabID, "kind", string(req.Kind), "origin", origin, "popup", req.Popup, "reload", req.Reload,
		"tab_active", active, "secure", secure, "message_units", req.MessageUnits, "truncated", truncated,
		"routes", "operator_modal_or_agent_handle_dialog")
	b.postState()
	b.startBrowserSettlement(func() { // a close prompt on a background tab brings that tab forward first
		b.mu.Lock()
		closing := b.shuttingDown
		b.mu.Unlock()
		selected := b.closePromptRaised(req.DialogID, ev.Handle, tabID, dialog, active)
		b.focusShellForDialog(req.DialogID, ev.Handle, closing || tabID == "" || selected)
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
		return secureTextShown(dialogs)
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
		if d.secure && (b.secureSignOutForcesLeave() || b.captureWithheldHandleLocked(d.handle)) {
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

// answerJSDialog answers one pending dialog. The first result is the error_code
// a reply carries on failure. source is "operator" or "agent".
func (b *browserWiring) answerJSDialog(id string, accept bool, text, source string) (pendingJSDialog, string, error) {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return pendingJSDialog{}, "js_dialog_unknown", fmt.Errorf("JavaScript dialog %q is not waiting", id)
	}
	b.mu.Lock()
	var held *pendingJSDialog
	for i := range b.pageAccess.dialogs {
		if b.pageAccess.dialogs[i].dialogID == n {
			held = &b.pageAccess.dialogs[i]
		}
	}
	if held == nil {
		b.mu.Unlock()
		return pendingJSDialog{}, "js_dialog_unknown", fmt.Errorf("JavaScript dialog %s is not waiting", id)
	}
	d := *held
	b.mu.Unlock()
	if d.dialog.Kind != seam.BrowserJSDialogPrompt {
		text = "" // only a prompt carries input
	}
	respondErr := b.respondJSDialog(n, accept, text)
	if respondErr == nil || errors.Is(respondErr, cef.ErrJSDialogGone) {
		b.removeJSDialog(n)
	}
	b.postState()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", n, "tab_id", d.dialog.TabID,
		"kind", string(d.dialog.Kind), "origin", d.dialog.Origin, "accepted", accept, "input_units", len(utf16.Encode([]rune(text))),
		"source", source, "secure", d.secure, "waited_ms", time.Since(d.raised).Milliseconds()}
	if respondErr != nil {
		code := "js_dialog_gone"
		effect := "js_dialog_no_longer_pending"
		if !errors.Is(respondErr, cef.ErrJSDialogGone) {
			code = "js_dialog_answer_failed"
			effect = "js_dialog_not_answered"
			var dispatch *cef.DispatchError
			if errors.As(respondErr, &dispatch) && dispatch.EffectStarted {
				code, effect = "js_dialog_answer_unconfirmed", "js_dialog_answer_unconfirmed"
			}
		}
		b.log.Warn("browser js dialog answer failed", append(args, "effect", effect, "error_code", code, "error", respondErr.Error())...)
		return d, code, respondErr
	}
	b.log.Info("browser js dialog decided", append(args, "decision", "answered")...)
	b.closePromptAnswered(d, accept, source)
	return d, "", nil
}

// decideJSDialog applies the operator's choice on one pending dialog.
func (b *browserWiring) decideJSDialog(cmd bridge.BrowserControlEvent) (string, error) {
	_, code, err := b.answerJSDialog(cmd.RequestID, cmd.Action == bridge.BrowserActionJSDialogAccept, cmd.Text, "operator")
	return code, err
}

// answerToolDialog is browser handle_dialog: the same answer the operator's
// modal gives, under the browser mutation admission the context carries.
func (b *browserWiring) answerToolDialog(ctx context.Context, dialogID string, accept bool, text string) browsertools.DialogReceipt {
	execution := tools.ExecutionContextFrom(ctx)
	action := "dismiss"
	if accept {
		action = "accept"
	}
	r := browsertools.DialogReceipt{OperationID: seam.NewOpaqueID(), ParentOperationID: execution.OperationID,
		ToolCallID: execution.ToolCallID, ConfigRevision: execution.ConfigRevision, Action: action, DialogID: dialogID, Outcome: "done"}
	d, code, err := b.answerJSDialog(dialogID, accept, text, "agent")
	r.TabID, r.Kind = d.dialog.TabID, string(d.dialog.Kind)
	if err != nil {
		r.Outcome, r.ErrorCode, r.Error = "rejected", code, err.Error()
		if code == "js_dialog_answer_unconfirmed" {
			r.Outcome = "effect_interrupted"
		}
	}
	return r
}

// toolDialogLocked is the dialog the tab's page is blocked in, as the agent sees
// it (list_tabs). Caller holds b.mu; a secure tab is never listed, so never here.
func (b *browserWiring) toolDialogLocked(tabID string) *browsertools.DialogInfo {
	for _, d := range b.pageAccess.dialogs {
		if d.dialog.TabID == tabID && !d.secure {
			return &browsertools.DialogInfo{ID: d.dialog.ID, Kind: string(d.dialog.Kind), Origin: d.dialog.Origin,
				Message: d.dialog.Message, Truncated: d.dialog.Truncated, DefaultText: d.dialog.DefaultText}
		}
	}
	return nil
}

func (b *browserWiring) respondJSDialog(id uint64, accept bool, text string) error {
	if b.adapter == nil {
		return errors.New("browser host is not running")
	}
	return b.adapter.host.RespondJSDialog(id, accept, text)
}
