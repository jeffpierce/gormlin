package main

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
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
	if b.activeHandle == tab.Handle {
		b.activeTabID = newID
	}
	closed := len(b.closedTabs)
	b.mu.Unlock()
	b.log.Info("browser last tab closed and recorded for reopen", "module", string(seam.ModuleBrowser), "receipt", true,
		"closed_tab_id", oldID, "replacement_tab_id", newID, "native_handle", handle,
		"recorded", !snapshot.Secure, "closed_tabs", closed)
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
