package main

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// controlLibraryEdit removes saved pages and visits at the operator's request.
// The Palace delete is the authority: the in-memory list changes only after it
// succeeds, and a failure is returned with its cause. librarySaveMu is held
// throughout so a session capture cannot write a removed visit back from the
// list it copied before the removal.
func (b *browserWiring) controlLibraryEdit(ctx context.Context, cmd bridge.BrowserControlEvent, result bridge.BrowserControlResult) bridge.BrowserControlResult {
	reject := func(code string, err error) bridge.BrowserControlResult {
		b.log.Error("browser library edit failed", "effect", "bookmark_or_history_edit_not_applied", "module", "browser", "receipt", true, "action", cmd.Action,
			"error_code", code, "error", err.Error())
		result.Outcome, result.ErrorCode, result.Error = "rejected", code, err.Error()
		return result
	}
	if b.libraryStore == nil {
		return reject("library_unavailable", errors.New("browser library store unavailable"))
	}
	b.librarySaveMu.Lock()
	defer b.librarySaveMu.Unlock()
	b.mu.Lock()
	admissionErr := b.admitOrdinaryMutationLocked(ctx)
	b.mu.Unlock()
	if admissionErr != nil {
		return reject("browser_closing", admissionErr)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	started := time.Now()
	removed := 0
	switch cmd.Action {
	case bridge.BrowserActionBookmarkRemove:
		mark, err := b.libraryStore.RemoveBookmark(ctx, cmd.URL)
		if err != nil {
			// The star or list that offered the removal was out of date: read
			// the store again for the pages showing that address.
			b.mu.Lock()
			b.forgetTabsBookmarkedLocked(cmd.URL)
			b.mu.Unlock()
			b.postState()
			return reject("bookmark_remove_failed", err)
		}
		b.mu.Lock()
		kept := b.bookmarks[:0]
		for _, m := range b.bookmarks {
			if m.URL != mark.URL {
				kept = append(kept, m)
			}
		}
		b.bookmarks = kept
		unstarred := b.setTabsBookmarkedLocked(mark.URL, false)
		b.mu.Unlock()
		b.log.Info("browser bookmark star cleared", "module", "browser", "receipt", true, "bookmark_id", mark.ID, "tabs_unstarred", unstarred)
		removed = 1
	case bridge.BrowserActionHistoryRemove, bridge.BrowserActionHistoryClear:
		var err error
		if cmd.Action == bridge.BrowserActionHistoryClear {
			removed, err = b.libraryStore.ClearHistory(ctx)
		} else {
			removed, err = b.libraryStore.RemoveHistoryURL(ctx, cmd.URL)
		}
		if err != nil {
			return reject("history_remove_failed", err)
		}
		b.dropHistory(cmd.Action == bridge.BrowserActionHistoryClear, cmd.URL)
	}
	b.mu.Lock()
	b.populateLibraryLocked(&result)
	b.mu.Unlock()
	result.Outcome = "accepted"
	b.log.Info("browser library edit done", "module", "browser", "receipt", true, "action", cmd.Action,
		"removed", removed, "duration_ms", time.Since(started).Milliseconds())
	b.postState()
	return result
}

// dropHistory removes the visits from the in-memory list and forgets them in
// the tabs that recorded them, so the next visit to a page the tab is still on
// is recorded again instead of being taken for a duplicate notification.
func (b *browserWiring) dropHistory(all bool, url string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	gone := map[string]bool{}
	kept := b.history[:0]
	for _, e := range b.history {
		if all || e.URL == url {
			gone[e.ID] = true
			continue
		}
		kept = append(kept, e)
	}
	b.history = kept
	for _, tab := range b.tabs {
		if gone[tab.historyEntryID] {
			tab.historyEntryID, tab.lastHistoryAddress = "", ""
		}
	}
	b.historyStatus.Revision++
	if !b.historyStatus.Loading {
		b.historyStatus.ReceiptID = string(seam.NewOpaqueID())
	}
}
