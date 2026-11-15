package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Where the keyboard goes when the operator comes back to the window, and on
// Linux when the operator clicks into the application's own controls while a
// page holds the keyboard. The native side decides what it can see
// (shim_window_return.c, shim_linux_key_route.c); this file applies the parts
// that need the tab list and input ownership.

const keyboardFocusTimeout = 2 * time.Second

// observeKeyboardReturn logs a native keyboard decision about a page tab and,
// when the window came back to a page that held the keyboard, gives it back.
func (b *browserWiring) observeKeyboardReturn(ev cef.Event) {
	b.mu.Lock()
	tabID := ""
	if tab := b.tabs[ev.Handle]; tab != nil {
		tabID = tab.ID
	}
	b.mu.Unlock()
	if ev.KeyboardReturn == cef.KeyboardBackToPage {
		work, finish, err := b.beginOrdinaryWork(context.Background())
		if err != nil {
			return
		}
		b.startBrowserSettlement(func() { defer finish(); b.returnKeyboardToPage(work, ev.Handle, tabID) })
		return
	}
	b.log.Info("browser keyboard return", "module", string(seam.ModuleBrowser), "receipt", true,
		"decision", ev.KeyboardReturn, "handle", ev.Handle, "tab_id", tabID)
}

// returnKeyboardToPage gives the page the keyboard it had when the window was
// left. It runs on the host's turn after Chromium's own activation focus, which
// went to the shell. The page must still be the visible tab and the operator,
// not an agent, must own input; otherwise the shell keeps the keyboard, as it
// does when no page had it.
func (b *browserWiring) returnKeyboardToPage(work context.Context, handle cef.Handle, tabID string) {
	owner := b.ownerSnapshot()
	b.mu.Lock()
	active, visible := handle == b.activeHandle && b.tabs[handle] != nil, b.stageVisible
	b.mu.Unlock()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "decision", cef.KeyboardBackToPage,
		"handle", handle, "tab_id", tabID, "tab_active", active, "stage_visible", visible, "owner_state", owner.State}
	cause := ""
	switch {
	case b.adapter == nil:
		cause = "browser_not_running"
	case !active:
		cause = "tab_no_longer_active"
	case !visible:
		cause = "stage_not_visible"
	case owner.State != "human":
		cause = "input_not_human"
	}
	if cause == "" {
		ctx, cancel := context.WithTimeout(work, keyboardFocusTimeout)
		err := b.focusNativeTab(ctx, b.adapter.host, handle, tabID, "window_returned", visible)
		cancel()
		if err == nil {
			b.log.Info("browser keyboard return", append(args, "outcome", "page_focus_requested")...)
			return
		}
		cause, args = "page_focus_rejected", append(args, "error", err.Error())
	}
	args = append(args, "outcome", "shell_focused", "cause", cause)
	if b.focusAddress == nil {
		b.log.Warn("browser keyboard return", append(args, "effect", "keys_go_where_the_window_put_focus",
			"error", "shell focus is not wired")...)
		return
	}
	if work.Err() != nil {
		return
	} // canceled focus is not a new shell-focus request after Stay
	ctx, cancel := context.WithTimeout(work, keyboardFocusTimeout)
	err := b.focusAddress(ctx)
	cancel()
	if err != nil {
		b.log.Warn("browser keyboard return", append(args, "effect", "keys_go_where_the_window_put_focus",
			"error", err.Error())...)
		return
	}
	b.log.Info("browser keyboard return", args...)
}

// ShellPointerDown is the operator pressing a pointer button in the
// application's own controls; the shell reports it on Linux, where the page
// keeps X focus otherwise. received is when the report reached the host. A page
// that holds X focus gives it up so typed keys reach the control that was
// clicked. A page the host gave the keyboard to after that moment keeps it:
// the same press asked for it (a tab, a bookmark, a toolbar button).
func (b *browserWiring) ShellPointerDown(_ context.Context, received time.Time) {
	b.mu.Lock()
	handle, tabID, givenAt := b.activeHandle, b.activeTabID, b.pageKeyboardAt
	b.mu.Unlock()
	args := []any{"module", string(seam.ModuleBrowser), "handle", handle, "tab_id", tabID}
	switch {
	case b.adapter == nil || handle == 0:
		b.log.Debug("browser page keyboard release", append(args, "decision", "skipped", "cause", "no_page_tab")...)
		return
	case givenAt.After(received):
		b.log.Debug("browser page keyboard release", append(args, "decision", "skipped",
			"cause", "page_given_the_keyboard_after_the_press")...)
		return
	}
	before, after, err := b.adapter.host.PageFocusOwner(handle, true)
	args = append(args, "focus_owner_before", before, "focus_owner_after", after)
	switch {
	case err != nil:
		b.log.Warn("browser page keyboard release", append(args, "receipt", true,
			"effect", "keys_may_still_reach_the_page", "error", err.Error())...)
	case after == "page_view":
		b.log.Warn("browser page keyboard release", append(args, "receipt", true,
			"effect", "keys_may_still_reach_the_page", "cause", "x_focus_stayed_on_the_page")...)
	case before == "page_view":
		b.log.Info("browser page keyboard release", append(args, "receipt", true, "decision", "released")...)
	default:
		b.log.Debug("browser page keyboard release", append(args, "decision", "page_did_not_hold_the_keyboard")...)
	}
}
