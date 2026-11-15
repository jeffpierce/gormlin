package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A page that asks before it closes (beforeunload: Leave this page?) must be
// seen to be answered, and the shell shows a page's dialog only over its own
// tab. So, as Chrome does, a background tab whose close prompt comes up becomes
// the active tab, and after one prompt is answered the next waiting one is
// shown. A quit (Windows and Linux) asks every page the same way; Stay cancels
// it, and the tabs whose pages agreed meanwhile are closed tabs like any other.

const closePromptSwitchTimeout = 5 * time.Second

// closePrompt: a tab page's own prompt for leaving, not a reload or a popup's.
func closePrompt(d bridge.BrowserJSDialog) bool {
	return d.Kind == seam.BrowserJSDialogBeforeUnload && !d.Reload && !d.Popup
}

func (b *browserWiring) quitAsking() bool {
	return b.adapter != nil && b.adapter.host != nil && b.adapter.host.WindowClosePending()
}

// closePromptRaised runs off the fan-out when a dialog comes up. It returns
// whether the dialog's tab is the active one afterwards.
func (b *browserWiring) closePromptRaised(id uint64, handle cef.Handle, tabID string, dialog bridge.BrowserJSDialog, active bool) bool {
	if !closePrompt(dialog) {
		return active
	}
	b.mu.Lock()
	req := b.tabCloses[handle]
	if req != nil && req.terminal {
		req = nil
	}
	if tab := b.tabs[handle]; tab != nil {
		intent := tab.homePrompt
		if intent == nil {
			intent = tab.homeSettlement
		}
		if intent == nil {
			intent = tab.homeIntent
		}
		if intent != nil && !intent.declined {
			intent.promptID = id
			tab.homePrompt = intent
		}
	}
	closeID := seam.OpaqueID("")
	if req != nil {
		closeID = req.closeID
		if !req.promptRaised {
			req.promptRaised = true
			close(req.prompted)
		}
	}
	b.mu.Unlock()
	quitting := b.quitAsking()
	if req == nil && !quitting {
		return active // a navigation's prompt: it stays with its own tab
	}
	b.log.Info("browser tab close waits on the page's prompt", "module", string(seam.ModuleBrowser), "receipt", true,
		"dialog_id", id, "tab_id", tabID, "native_handle", handle, "close_id", closeID, "for_quit", req == nil,
		"tab_active", active, "next", "person_answers_leave_or_stay")
	if active {
		return true
	}
	return b.showClosePromptTab(tabID, id, "prompt_raised")
}

// closePromptAnswered follows an answered dialog: Stay on a closing tab's
// prompt keeps the tab, and the next close prompt still waiting is shown.
func (b *browserWiring) closePromptAnswered(d pendingJSDialog, accept bool, source string) {
	if !closePrompt(d.dialog) {
		return
	}
	if !accept {
		if b.declineFinalHome(d.handle, d.dialogID) {
			b.postState()
			b.saveLibrary()
		}
		// Native CloseTicket owns the exact browser/attempt Stay settlement.
	} else {
		b.releaseFinalHomePrompt(d.handle, d.dialogID)
	}
	b.presentNextClosePrompt("previous_prompt_answered")
}

// presentNextClosePrompt shows a waiting close prompt's tab when the active
// tab has no dialog of its own.
func (b *browserWiring) presentNextClosePrompt(why string) {
	quitting := b.quitAsking()
	b.mu.Lock()
	activeHasDialog := false
	var next *pendingJSDialog
	for i := range b.pageAccess.dialogs {
		d := &b.pageAccess.dialogs[i]
		activeHasDialog = activeHasDialog || d.dialog.TabID == b.activeTabID
		pending := b.tabCloses[d.handle] != nil && !b.tabCloses[d.handle].terminal
		if next == nil && closePrompt(d.dialog) && (pending || quitting) {
			next = d
		}
	}
	var chosen pendingJSDialog
	if next != nil {
		chosen = *next
	}
	b.mu.Unlock()
	if activeHasDialog || next == nil {
		return
	}
	b.startBrowserSettlement(func() {
		if b.showClosePromptTab(chosen.dialog.TabID, chosen.dialogID, why) {
			b.focusShellForDialog(chosen.dialogID, chosen.handle, true)
		}
	})
}

func (b *browserWiring) showClosePromptTab(tabID string, dialogID uint64, why string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), closePromptSwitchTimeout)
	defer cancel()
	ctx, guardErr := b.closePromptPresentationContext(ctx, tabID, dialogID)
	if guardErr != nil {
		return false
	}
	err := b.switchTab(ctx, tabID)
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "dialog_id", dialogID, "tab_id", tabID, "why", why}
	if err != nil {
		b.log.Warn("browser tab not shown for its close prompt", append(args, "error", err,
			"effect", "the_prompt_waits_on_a_background_tab_until_it_is_selected")...)
		return false
	}
	b.log.Info("browser tab shown for its close prompt", args...)
	return true
}

// watchQuitCancelled waits for quits that end with the window still open.
func (b *browserWiring) watchQuitCancelled(ctx context.Context, host *cef.Host) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-host.WindowCloseCancelled():
			b.reconcileQuitCancelled(host)
		}
	}
}

// reconcileQuitCancelled: while the quit waited, the tab session was kept
// through the closes it asked for. The pages that agreed are gone, so their
// tabs leave the strip now (reopenable); prompts the quit raised on other
// pages are answered Stay, as Chrome keeps every tab when a quit is cancelled.
func (b *browserWiring) reconcileQuitCancelled(host *cef.Host) {
	b.mu.Lock()
	keys := make([]cef.BrowserKey, 0, len(b.tabOrder))
	for _, handle := range b.tabOrder {
		if tab := b.tabs[handle]; tab != nil {
			keys = append(keys, tab.Key)
		}
	}
	b.mu.Unlock()
	closed, last := 0, cef.Handle(0)
	for _, key := range keys {
		if !key.Valid() || !host.BrowserClosed(key) {
			continue
		}
		handle := key.Handle()
		b.presentationMu.Lock()
		reconciled, _ := b.reconcileClosedTabExactLocked(handle, key, "quit_cancelled")
		b.presentationMu.Unlock()
		if reconciled {
			closed, last = closed+1, handle
		}
		b.settleTabCloseKey(key, "quit_cancelled", reconciled, nil)
	}
	b.mu.Lock()
	remaining := len(b.tabOrder)
	b.mu.Unlock()
	b.log.Info("browser quit cancelled", "module", string(seam.ModuleBrowser), "receipt", true,
		"tabs_closed_during_quit", closed, "quit_prompt_policy", "native_matching_attempt_only", "remaining_tabs", remaining,
		"effect", "window_stays_open")
	b.postState()
	b.saveLibrary()
	if closed > 0 {
		b.restoreFinalTabIfNone(last, "quit_cancelled")
	}
}
