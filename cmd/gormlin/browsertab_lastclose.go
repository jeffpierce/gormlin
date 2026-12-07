package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
