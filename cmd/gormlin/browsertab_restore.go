package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const finalTabRestoreTimeout = 20 * time.Second

// restoreFinalTabIfNone keeps the invariant that the final tab is never
// destroyed: a native close that left no tab is answered with a Home tab.
// Creation waits on the host queue, so it runs off the event fan-out.
func (b *browserWiring) restoreFinalTabIfNone(closed cef.Handle, source string) {
	b.mu.Lock()
	none := len(b.tabOrder) == 0 && !b.shuttingDown
	closedTabID := ""
	if len(b.closedTabs) > 0 && b.closedTabs[0].Handle == closed {
		closedTabID = b.closedTabs[0].ID
	}
	b.mu.Unlock()
	if !none || b.browserWindowTearingDown() {
		return
	}
	go b.restoreFinalTab(closed, closedTabID, source)
}

func (b *browserWiring) restoreFinalTab(closed cef.Handle, closedTabID, source string) {
	ctx, cancel := context.WithTimeout(context.Background(), finalTabRestoreTimeout)
	defer cancel()
	started := time.Now()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "closed_native_handle", closed,
		"closed_tab_id", closedTabID, "source", source, "url", localBrowserHomeURL}
	b.mu.Lock()
	remaining := len(b.tabOrder)
	b.mu.Unlock()
	if remaining != 0 { // another tab was created first
		b.log.Info("browser final tab restore skipped", append(args, "remaining_tabs", remaining)...)
		return
	}
	tabID, err := b.createTabWith(ctx, localBrowserHomeURL, false,
		tabCreateOptions{cause: causeFinalTabRestore, pageOwner: true})
	args = append(args, "elapsed_ms", time.Since(started).Milliseconds())
	if err != nil {
		b.mu.Lock()
		if len(b.tabOrder) == 0 {
			b.stateError = "The last Browser tab closed and Gormlin could not open a Home tab: " + err.Error()
		}
		b.mu.Unlock()
		b.log.Error("browser final tab restore failed", append(args, "effect", "browser_has_no_tab_open", "error", err)...)
		b.postState()
		return
	}
	b.log.Info("browser final tab restored", append(args, "tab_id", tabID)...)
}
