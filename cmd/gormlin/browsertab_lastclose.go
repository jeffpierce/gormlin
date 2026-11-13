package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// recordLastTabClosed is the close of the final tab. The native child is kept
// (it is navigated Home), but the page the operator closed is a closed tab like
// any other: it goes to the reopen history, and the child that stays becomes a
// new tab with its own identity and none of the closed page's replay state.
// snapshot was taken before the Home navigation, while the tab still described
// the closed page. A secure tab leaves no record, as everywhere else.
func (b *browserWiring) recordLastTabClosed(handle cef.Handle, snapshot browserTabState, oldID string) {
	b.mu.Lock()
	tab := b.tabs[handle]
	if tab == nil || tab.ID != oldID {
		b.mu.Unlock()
		return
	}
	snapshot.reopenSlot = 1
	if !snapshot.Secure {
		b.closedTabs = append([]browserTabState{snapshot}, b.closedTabs...)
	}
	newID := string(seam.NewOpaqueID())
	tab.ID, tab.Pinned = newID, false
	tab.postReached, tab.lastGetURL = false, ""
	tab.untouchedHome = !snapshot.Secure
	if b.activeHandle == tab.Handle {
		b.activeTabID = newID
	}
	closed := len(b.closedTabs)
	b.mu.Unlock()
	b.log.Info("browser last tab closed and recorded for reopen", "module", string(seam.ModuleBrowser), "receipt", true,
		"closed_tab_id", oldID, "replacement_tab_id", newID, "native_handle", handle,
		"recorded", !snapshot.Secure, "closed_tabs", closed)
}

// returnClosedTab puts a closed tab whose reopen failed back at the front of
// the reopen list, so the operator can try again. reopenClosedTab takes the
// entry before opening it, so a second reopen meanwhile takes the next one.
func (b *browserWiring) returnClosedTab(closed browserTabState) {
	b.mu.Lock()
	b.closedTabs = append([]browserTabState{closed}, b.closedTabs...)
	closedTabs := len(b.closedTabs)
	b.mu.Unlock()
	b.log.Info("browser closed tab returned to the reopen list", "module", string(seam.ModuleBrowser), "receipt", true,
		"closed_tab_id", closed.ID, "closed_tabs", closedTabs)
	b.postState()
	b.saveLibrary()
}

// restoreTabSlot puts a reopened tab back at the strip position it closed from,
// or at the end when fewer tabs remain. A pinned/unpinned boundary still wins.
func (b *browserWiring) restoreTabSlot(tabID string, slot int) {
	b.mu.Lock()
	last := len(b.tabOrder) - 1
	b.mu.Unlock()
	if slot > last {
		slot = last
	}
	err := b.moveTab(tabID, slot)
	b.log.Info("browser reopened tab position restored", "module", string(seam.ModuleBrowser), "receipt", true,
		"tab_id", tabID, "slot", slot, "error", err)
}

// reuseUntouchedHome reopens a closed tab into the Home tab that replaced the
// last closed tab, when that Home was never used: the strip ends where it
// started. It reports false (and changes nothing) when a new tab is needed.
func (b *browserWiring) reuseUntouchedHome(ctx context.Context, closed browserTabState, url string) bool {
	b.mu.Lock()
	var home *browserTabState
	if len(b.tabOrder) == 1 {
		home = b.tabs[b.tabOrder[0]]
	}
	if home == nil || !home.untouchedHome || closed.Secure || b.activeHandle != home.Handle {
		b.mu.Unlock()
		return false
	}
	homeID := home.ID
	b.mu.Unlock()
	r := b.issueNavigation(withNavigationCause(tools.WithOrigin(ctx, b.toolbarOrigin), "closed_tab_reopen"), bridge.BrowserActionNavigate, url)
	if r.Outcome != "issued" {
		b.log.Warn("browser closed tab reopen into untouched home failed", "module", string(seam.ModuleBrowser), "receipt", true,
			"closed_tab_id", closed.ID, "tab_id", homeID, "outcome", r.Outcome, "error_code", r.ErrorCode, "effect", "falls_back_to_new_tab")
		return false
	}
	b.mu.Lock()
	home.untouchedHome = false
	b.mu.Unlock()
	if closed.Pinned {
		_ = b.setTabPinned(homeID, true)
	}
	b.log.Info("browser closed tab reopened", "module", string(seam.ModuleBrowser), "receipt", true,
		"closed_tab_id", closed.ID, "reopen_as", "reused_untouched_home", "tab_id", homeID, "navigation_url", url)
	b.postState()
	b.saveLibrary()
	return true
}
