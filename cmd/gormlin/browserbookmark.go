package main

import (
	"context"
	"fmt"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The address-bar star shows whether the active page has a bookmark anywhere
// in the bookmarks store. The loaded list holds only the newest bookmarks, so
// the star is read from the store for each tab's address, never from that list.

const bookmarkStoreTimeout = 5 * time.Second

// tabBookmark is one tab's star state.
type tabBookmark struct {
	readURL string // the address on was read or set for; "" when not known
	on      bool
	reading string // the address a store read is running for; "" when none
	// epoch moves when the host sets the state itself after a bookmark change,
	// so a store read that started before that change cannot overwrite it.
	epoch uint64
}

// onFor is the star for url: lit only when the state was read for url.
func (t tabBookmark) onFor(url string) bool { return t.on && t.readURL == url }

func bookmarkable(url string) bool { return url != "" && url != "about:blank" }

// claimBookmarkReadLocked starts at most one store read per tab, and none for
// a secure tab (it is never bookmarked), an address already known, or while a
// read is running (that read starts the next one when it finishes).
func (b *browserWiring) claimBookmarkReadLocked(tab *browserTabState) (string, uint64, bool) {
	if b.workClosing || b.shuttingDown || tab == nil || tab.Secure || tab.Private || b.libraryStore == nil || !bookmarkable(tab.URL) {
		return "", 0, false
	}
	if tab.bookmark.readURL == tab.URL || tab.bookmark.reading != "" {
		return "", 0, false
	}
	tab.bookmark.reading = tab.URL
	return tab.URL, tab.bookmark.epoch, true
}

// Caller holds b.mu. Capture the epoch and exact native tab before scheduling.
func (b *browserWiring) startTabBookmarkReadLocked(tab *browserTabState, cause string) {
	if tab == nil || !tab.Key.Valid() {
		return
	}
	url, epoch, read := b.claimBookmarkReadLocked(tab)
	if !read {
		return
	}
	work, finish, err := b.beginOrdinaryWorkLocked(context.Background())
	if err != nil {
		tab.bookmark.reading = ""
		return
	}
	key := tab.Key
	b.startBrowserSettlement(func() {
		defer finish()
		b.readTabBookmark(work, key, url, epoch, cause)
	})
}

// Follow a changed address within this same admitted body, never by acquiring
// another epoch after a delayed launch or an old parent context's cancellation.
func (b *browserWiring) readTabBookmark(work context.Context, key cef.BrowserKey, url string, epoch uint64, cause string) {
	for {
		next, nextEpoch, again := b.readTabBookmarkOnce(work, key, url, epoch, cause)
		if !again {
			return
		}
		url, epoch, cause = next, nextEpoch, "address_changed_during_read"
	}
}

func (b *browserWiring) readTabBookmarkOnce(work context.Context, key cef.BrowserKey, url string, epoch uint64, cause string) (string, uint64, bool) {
	handle := key.Handle()
	b.mu.Lock()
	tab := b.tabs[handle]
	valid := tab != nil && tab.Key == key && !tab.Secure && !tab.Private
	current := valid && tab.URL == url && tab.bookmark.epoch == epoch && tab.bookmark.reading == url
	admitted := b.admitOrdinaryMutationLocked(work) == nil
	if !current || !admitted {
		if valid && tab.bookmark.reading == url {
			tab.bookmark.reading = ""
		}
		var next string
		var nextEpoch uint64
		var again bool
		if valid && admitted {
			next, nextEpoch, again = b.claimBookmarkReadLocked(tab)
		}
		b.mu.Unlock()
		return next, nextEpoch, again
	}
	b.mu.Unlock()
	started := time.Now()
	ctx, cancel := context.WithTimeout(work, bookmarkStoreTimeout)
	on, err := b.libraryStore.IsBookmarked(ctx, url)
	cancel()
	b.mu.Lock()
	tab = b.tabs[handle]
	if tab == nil || tab.Key != key {
		b.mu.Unlock()
		b.log.Debug("browser tab bookmark read dropped", "module", string(seam.ModuleBrowser), "handle", handle, "cause", "tab_closed")
		return "", 0, false
	}
	if tab.bookmark.reading == url {
		tab.bookmark.reading = ""
	}
	before := tab.bookmark.onFor(tab.URL)
	outcome := "applied"
	switch {
	case b.admitOrdinaryMutationLocked(work) != nil:
		outcome = "cancelled_work_epoch"
	case tab.Secure:
		outcome = "superseded_by_profile"
	case tab.URL != url:
		outcome = "superseded_by_address"
	case tab.bookmark.epoch != epoch:
		outcome = "superseded_by_bookmark_change"
	default:
		// A failed read leaves the star unlit for this address rather than
		// reading again on every state post; bookmarking still keeps an
		// existing bookmark, so the unlit star cannot lead to a removal.
		tab.bookmark.readURL, tab.bookmark.on = url, on && err == nil
	}
	changed := tab.bookmark.onFor(tab.URL) != before
	var next string
	var nextEpoch uint64
	var again bool
	if b.admitOrdinaryMutationLocked(work) == nil {
		next, nextEpoch, again = b.claimBookmarkReadLocked(tab)
	}
	tabID := tab.ID
	b.mu.Unlock()
	fields := []any{"module", string(seam.ModuleBrowser), "receipt", true, "tab_id", tabID, "handle", handle,
		"cause", cause, "target_url", secureLogURL(false, url), "outcome", outcome, "bookmarked", on,
		"star_changed", changed, "duration_ms", time.Since(started).Milliseconds()}
	if err != nil {
		fields = append(fields, "error", err.Error())
	}
	switch {
	case err != nil && outcome == "applied":
		b.log.Warn("browser tab bookmark read", append(fields, "effect", "star_unlit_for_this_address")...)
	case changed:
		b.log.Info("browser tab bookmark read", fields...)
	default:
		b.log.Debug("browser tab bookmark read", fields...)
	}
	if changed {
		b.postState()
	}
	return next, nextEpoch, again
}

// setTabsBookmarkedLocked records a bookmark change the host just made on
// every tab showing url, so the star follows without another store read.
func (b *browserWiring) setTabsBookmarkedLocked(url string, on bool) int {
	n := 0
	for _, tab := range b.tabs {
		if tab.Secure || tab.Private || tab.URL != url {
			continue
		}
		tab.bookmark.readURL, tab.bookmark.on = url, on
		tab.bookmark.epoch++
		n++
	}
	return n
}

// forgetTabsBookmarkedLocked drops what the tabs showing url know after the
// store refused a removal, so the next state post reads the store again.
func (b *browserWiring) forgetTabsBookmarkedLocked(url string) {
	for _, tab := range b.tabs {
		if tab.URL == url {
			tab.bookmark.readURL = ""
			tab.bookmark.epoch++
		}
	}
}

// addBookmark bookmarks the active page, or keeps the bookmark it already has
// anywhere in the store. It never removes one: as in Chrome, the bookmark key
// on a bookmarked page leaves it bookmarked, and the star removes only through
// bookmark_remove, which names the address the operator saw bookmarked.
// source is browser_chrome (the star or the key with focus in the chrome) or
// page_key (the key with focus in the page).
func (b *browserWiring) addBookmark(source string) error {
	return b.addBookmarkContext(context.Background(), source)
}
func (b *browserWiring) addBookmarkContext(ctx context.Context, source string) error {
	ctx, finish, err := b.beginOrdinaryWork(ctx)
	if err != nil {
		return err
	}
	defer finish()
	if b.libraryStore == nil {
		return fmt.Errorf("browser library store unavailable")
	}
	b.mu.Lock()
	if err := b.admitOrdinaryMutationLocked(ctx); err != nil {
		b.mu.Unlock()
		return err
	}
	tab := b.activeTabLocked()
	if tab == nil || !bookmarkable(tab.URL) {
		b.mu.Unlock()
		b.log.Info("browser bookmark page refused", "module", string(seam.ModuleBrowser), "receipt", true,
			"source", source, "cause", "no_bookmarkable_page")
		return fmt.Errorf("no bookmarkable observed page")
	}
	if b.refusePrivateStore("bookmark", tab) {
		b.mu.Unlock()
		return fmt.Errorf("a private tab can't be bookmarked")
	}
	if b.refuseSecureStore(ctx, "bookmark", tab) {
		b.mu.Unlock()
		return fmt.Errorf("%s: a secure tab can't be bookmarked", causeSecureStoreRefused)
	}
	url, title, tabID := tab.URL, tab.Title, tab.ID
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, bookmarkStoreTimeout)
	defer cancel()
	mark, added, err := b.libraryStore.AddBookmark(ctx, url, title)
	if err != nil {
		b.log.Warn("browser bookmark page failed", "module", string(seam.ModuleBrowser), "receipt", true,
			"effect", "page_not_bookmarked", "source", source, "tab_id", tabID, "error", err.Error())
		return err
	}
	b.mu.Lock()
	if added {
		b.bookmarks = append(b.bookmarks, mark)
	}
	marked := b.setTabsBookmarkedLocked(mark.URL, true)
	b.mu.Unlock()
	outcome := "kept_existing"
	if added {
		outcome = "added"
	}
	b.log.Info("browser bookmark page", "module", string(seam.ModuleBrowser), "receipt", true, "source", source,
		"tab_id", tabID, "bookmark_id", mark.ID, "outcome", outcome, "tabs_starred", marked)
	b.postState()
	return nil
}
