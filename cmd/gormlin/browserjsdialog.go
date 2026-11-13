package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	maxJSDialogs        = 32 // the shim table holds the same
	maxJSDialogMessage  = 2000
	maxJSDialogDefault  = 1000
	jsDialogDebugBounds = 200 // message runes a DEBUG line may carry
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
	tabID, secure, active := "", false, false
	if tab != nil {
		tabID, secure, active = tab.ID, tab.Secure, ev.Handle == b.activeHandle
	}
	if !ok && tab != nil { // beforeunload carries no origin: the tab's own page
		origin, ok = canonicalPageOrigin(tab.URL)
	}
	full := len(b.pageAccess.dialogs) >= maxJSDialogs
	b.mu.Unlock()
	if !ok {
		origin = "" // about:blank, file: and other host-less origins
	}
	if tabID == "" || full || req.Kind == "" {
		cause := "no_tab_to_anchor"
		if full {
			cause = "too_many_pending"
		} else if req.Kind == "" {
			cause = "unknown_dialog_kind"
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
	// The message is page content: its length is a receipt fact, its text only a bounded DEBUG one.
	b.log.Info("browser js dialog raised", "module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", req.DialogID,
		"tab_id", tabID, "kind", string(req.Kind), "origin", origin, "popup", req.Popup, "reload", req.Reload,
		"tab_active", active, "secure", secure, "message_units", req.MessageUnits, "truncated", truncated,
		"routes", "operator_modal_or_agent_handle_dialog")
	if b.log.Enabled(context.Background(), slog.LevelDebug) {
		shown, _ := clipRunes(message, jsDialogDebugBounds)
		b.log.Debug("browser js dialog message", "module", string(seam.ModuleBrowser), "dialog_id", req.DialogID, "message_bounded", shown)
	}
	b.postState()
	go func() { // a close prompt on a background tab brings that tab forward first
		b.focusShellForDialog(req.DialogID, ev.Handle, b.closePromptRaised(req.DialogID, ev.Handle, tabID, dialog, active))
	}()
}

// focusShellForDialog makes Esc, Enter and Tab reach the dialog. Witnessed cause on
// Linux: X sends a key to the window under the pointer, so with the pointer over
// the page view (a link click, outside the dialog) keys went to the blocked page
// whatever held focus; the page view takes no pointer input while the dialog waits
// (SetPageInput, restored in removeJSDialog). Then CEF focus moves from the page
// view to the shell, once more after 250 ms.
func (b *browserWiring) focusShellForDialog(id uint64, handle cef.Handle, active bool) {
	if b.focusAddress == nil || b.adapter == nil {
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(250 * time.Millisecond)
		}
		b.mu.Lock()
		waiting := false
		for _, d := range b.pageAccess.dialogs {
			waiting = waiting || d.dialogID == id
		}
		b.mu.Unlock()
		if !waiting {
			return
		}
		// A click in the page leaves CEF focus (and sometimes X focus) on the page view, so
		// blur it first, then give the shell focus; name who held X focus before and after.
		if attempt == 0 {
			applied, perr := b.adapter.host.SetPageInput(handle, false)
			b.log.Info("browser js dialog page input", "module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", id,
				"page_input", "off", "applied", applied, "error", perr)
		}
		if !active { // a background tab's dialog gets the shell's focus when its tab is switched to
			return
		}
		before, after, ferr := b.adapter.host.PageFocusOwner(handle, true)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := b.focusAddress(ctx)
		cancel()
		b.log.Info("browser js dialog focus owner", "module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", id,
			"attempt", attempt+1, "focus_owner_before", before, "focus_owner_after", after, "shell_focus_error", err, "error", ferr)
		if err != nil {
			b.log.Warn("browser js dialog focus handoff failed", "effect", "dialog_keys_may_reach_the_page_view", "module", string(seam.ModuleBrowser),
				"dialog_id", id, "attempt", attempt+1, "error", err)
			return
		}
		b.log.Debug("browser js dialog focus handed to shell", "module", string(seam.ModuleBrowser), "dialog_id", id, "attempt", attempt+1)
	}
}

// resetJSDialog drops a dialog CEF cancelled or whose tab closed.
func (b *browserWiring) resetJSDialog(ev cef.Event) {
	gone, removed := b.removeJSDialog(ev.JSDialog.DialogID)
	if !removed {
		return
	}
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
		applied, err := b.adapter.host.SetPageInput(gone.handle, true)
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

// jsDialogsLocked is the pending dialogs for a post or reply. Caller holds b.mu.
func (b *browserWiring) jsDialogsLocked() []bridge.BrowserJSDialog {
	out := make([]bridge.BrowserJSDialog, 0, len(b.pageAccess.dialogs))
	for _, d := range b.pageAccess.dialogs {
		out = append(out, d.dialog)
	}
	return out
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
	b.removeJSDialog(n)
	b.postState()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", n, "tab_id", d.dialog.TabID,
		"kind", string(d.dialog.Kind), "origin", d.dialog.Origin, "accepted", accept, "input_units", len(utf16.Encode([]rune(text))),
		"source", source, "secure", d.secure, "waited_ms", time.Since(d.raised).Milliseconds()}
	if respondErr != nil {
		code := "js_dialog_gone"
		if !errors.Is(respondErr, cef.ErrJSDialogGone) {
			code = "js_dialog_answer_failed"
		}
		b.log.Warn("browser js dialog answer failed", append(args, "effect", "js_dialog_not_answered", "error_code", code, "error", respondErr.Error())...)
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
