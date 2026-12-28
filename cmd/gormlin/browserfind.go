package main

import (
	"context"
	"errors"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// findInPage searches the active tab. next true goes to a match: the first one
// of a new text, the next or previous one of the same text. next false only
// counts and marks them (the bar was opened with the last text in it). An empty
// query clears the search. A step past the last match of the loaded part goes on
// through the rows the page has not loaded. The query text is not logged.
func (b *browserWiring) findInPage(ctx context.Context, query string, forward, next bool) error {
	b.mu.Lock()
	handle, tab := b.activeHandle, b.activeTabLocked()
	if tab == nil || b.adapter == nil {
		b.mu.Unlock()
		return errors.New("no active browser tab to search")
	}
	old := tab.find
	if old != nil && old.Searching && old.Query == query {
		b.mu.Unlock()
		return nil // Enter again while the rows are searched for the same text
	}
	var stop func()
	if old != nil {
		stop = old.stop
	}
	var find *tabFind
	rows := false
	if query != "" {
		if old != nil && old.Query == query {
			find, rows = old, next && old.exhausted(forward)
		} else {
			find = &tabFind{BrowserFind: seam.BrowserFind{Query: query}}
			if old != nil {
				find.Partial, find.unloaded, find.probed = old.unloaded, old.unloaded, old.probed
			}
		}
	}
	tab.find = find
	b.mu.Unlock()
	if stop != nil {
		stop()
	}
	if rows {
		b.searchRows(handle, find, query, forward)
		return nil
	}
	if err := b.adapter.host.Find(ctx, handle, query, forward, next); err != nil {
		b.log.Warn("browser find failed", "effect", "find_in_page_not_performed", "module", string(seam.ModuleBrowser), "handle", handle,
			"forward", forward, "next", next, "error", err)
		return err
	}
	b.log.Debug("browser find issued", "module", string(seam.ModuleBrowser), "handle", handle,
		"forward", forward, "next", next, "query_len", len(query))
	b.postState()
	return nil
}

// stopFind ends the active tab's search as the find bar closes, and gives the
// keyboard back to the page.
func (b *browserWiring) stopFind(ctx context.Context) error {
	b.mu.Lock()
	handle, tabID, visible := b.activeHandle, b.activeTabID, b.stageVisible
	b.mu.Unlock()
	if handle == 0 || b.adapter == nil {
		return nil
	}
	if err := b.endFind(ctx, handle, "bar_closed"); err != nil {
		return err
	}
	b.postState()
	return b.focusNativeTab(ctx, b.adapter.host, handle, tabID, "find_closed", visible)
}

// endFind ends the search of one tab, if it has one.
func (b *browserWiring) endFind(ctx context.Context, handle cef.Handle, cause string) error {
	b.mu.Lock()
	tab := b.tabs[handle]
	had := tab != nil && tab.find != nil
	var stop func()
	if had {
		stop, tab.find = tab.find.stop, nil
	}
	b.mu.Unlock()
	if stop != nil {
		stop()
	}
	if !had || b.adapter == nil {
		return nil
	}
	if err := b.adapter.host.StopFinding(ctx, handle); err != nil {
		b.log.Warn("browser find stop failed", "effect", "find_highlights_may_remain", "module", string(seam.ModuleBrowser), "handle", handle, "cause", cause, "error", err)
		return err
	}
	b.log.Debug("browser find stopped", "module", string(seam.ModuleBrowser), "handle", handle, "cause", cause)
	return nil
}

// endFindOnNewDocument ends a search when its tab shows another document.
// Chromium would otherwise take the same text for the old search and find
// nothing on the new page.
func (b *browserWiring) endFindOnNewDocument(handle cef.Handle) {
	ctx, cancel := context.WithTimeout(context.Background(), keyboardActionTimeout)
	defer cancel()
	_ = b.endFind(ctx, handle, "new_document") // endFind logged it
}

// observeFindResult records CEF's match count for a tab's search.
func (b *browserWiring) observeFindResult(ev cef.Event) {
	count, active, done := ev.Find.Count, ev.Find.ActiveOrdinal, ev.Find.Final
	b.log.Debug("browser find result", "module", string(seam.ModuleBrowser), "handle", ev.Handle,
		"identifier", ev.Find.Identifier, "count", count, "active", active, "final", done)
	if !done && active == 0 {
		return // a count on its way, before the match is chosen: it would flash "0 of 1" at every letter
	}
	b.mu.Lock()
	tab := b.tabs[ev.Handle]
	if tab == nil || tab.find == nil || tab.find.Searching {
		b.mu.Unlock()
		return
	}
	find := tab.find
	find.Count, find.Active, find.Done = count, active, done
	if done && !find.probed {
		find.probed = true
		go b.probeFindRows(ev.Handle, find)
	}
	b.mu.Unlock()
	b.postState()
}
