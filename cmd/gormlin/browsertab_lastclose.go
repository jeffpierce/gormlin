package main

import (
	"context"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordLastTabClosed retains the ordinary tab's UI/native identity while
// preserving its prior page as an ordered reopen snapshot. Native observations,
// not issuance, replace that tab's live document/replay state.
func (b *browserWiring) recordLastTabClosed(handle cef.Handle, snapshot browserTabState, oldID string) {
	b.mu.Lock()
	tab := b.tabs[handle]
	if tab == nil || tab.ID != oldID || tab.Secure {
		b.mu.Unlock()
		return
	}
	intent := b.prepareFinalHomeLocked(tab, snapshot)
	tab.navigationIntent = intent.navigation.operation
	b.mu.Unlock()
	b.recordFinalHomeIssued(intent, intent.navigation.operation)
}

// restoreTabSlot puts a reopened tab back at the strip position it closed from,
// or at the end when fewer tabs remain. A pinned/unpinned boundary still wins.
func (b *browserWiring) restoreTabSlot(ctx context.Context, tabID string, slot int) {
	b.mu.Lock()
	last := len(b.tabOrder) - 1
	b.mu.Unlock()
	if slot > last {
		slot = last
	}
	err := b.moveTabContext(ctx, tabID, slot)
	b.log.Info("browser reopened tab position reconciled", "module", string(seam.ModuleBrowser), "receipt", true,
		"tab_id", tabID, "slot", slot, "applied", err == nil, "error", err)
}
