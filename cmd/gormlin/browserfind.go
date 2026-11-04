package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// findInPage searches the active tab. next false starts a new search; true
// steps to the next or previous match of the running one. The query text is
// not logged.
func (b *browserWiring) findInPage(ctx context.Context, query string, forward, next bool) error {
	if query == "" {
		return errors.New("find query is empty")
	}
	b.mu.Lock()
	handle := b.activeHandle
	if handle == 0 || b.adapter == nil {
		b.mu.Unlock()
		return errors.New("no active browser tab to search")
	}
	if !next || b.chrome.find == nil || b.chrome.find.Query != query {
		b.chrome.find = &bridge.BrowserFind{Query: query}
		next = false
	}
	b.mu.Unlock()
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

// stopFind ends the active tab's search and drops its result.
func (b *browserWiring) stopFind(ctx context.Context) error {
	b.mu.Lock()
	handle := b.activeHandle
	had := b.chrome.find != nil
	b.chrome.find = nil
	b.mu.Unlock()
	if handle == 0 || b.adapter == nil {
		return nil
	}
	if err := b.adapter.host.StopFinding(ctx, handle); err != nil {
		b.log.Warn("browser find stop failed", "effect", "find_highlights_may_remain", "module", string(seam.ModuleBrowser), "handle", handle, "error", err)
		return err
	}
	b.log.Debug("browser find stopped", "module", string(seam.ModuleBrowser), "handle", handle, "had_search", had)
	b.postState()
	return nil
}

// stopFindOnTabChange ends a search left on the tab the operator just left.
func (b *browserWiring) stopFindOnTabChange(old cef.Handle) {
	b.mu.Lock()
	had := b.chrome.find != nil
	b.chrome.find = nil
	b.mu.Unlock()
	if !had || old == 0 || b.adapter == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), keyboardActionTimeout)
	defer cancel()
	if err := b.adapter.host.StopFinding(ctx, old); err != nil {
		b.log.Warn("browser find stop on tab change failed", "effect", "find_highlights_may_remain_on_previous_tab", "module", string(seam.ModuleBrowser), "handle", old, "error", err)
	}
}

// observeFindResult records CEF's match count for the active tab's search.
func (b *browserWiring) observeFindResult(ev cef.Event) {
	b.mu.Lock()
	if ev.Handle != b.activeHandle || b.chrome.find == nil {
		b.mu.Unlock()
		return
	}
	b.chrome.find.Count, b.chrome.find.Active, b.chrome.find.Done = ev.Find.Count, ev.Find.ActiveOrdinal, ev.Find.Final
	count, active, done := ev.Find.Count, ev.Find.ActiveOrdinal, ev.Find.Final
	b.mu.Unlock()
	b.log.Debug("browser find result", "module", string(seam.ModuleBrowser), "handle", ev.Handle,
		"identifier", ev.Find.Identifier, "count", count, "active", active, "final", done)
	b.postState()
}
