package main

import (
	"context"
	"errors"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// Each tab owns at most one pending selection. Repeated identical reports are
// coalesced by observeFavicon; a newer selection cancels/replaces the older one.
type faviconRead struct {
	ctx    context.Context
	key    cef.BrowserKey
	source string
	cancel context.CancelFunc
	finish func()
}
type faviconQueue struct {
	running int
	pending []*faviconRead
}

func (b *browserWiring) cancelFaviconReadLocked(tab *browserTabState) {
	read := tab.faviconRequest
	if read == nil {
		return
	}
	read.cancel()
	for i, pending := range b.favicons.pending {
		if pending == read {
			b.favicons.pending = append(b.favicons.pending[:i], b.favicons.pending[i+1:]...)
			break
		}
	}
	tab.faviconRequest = nil
}

// Caller holds b.mu. Only four workers and 128 pending selections. Pending
// metadata has no native or work-body ownership; admission happens at launch.
func (b *browserWiring) startFaviconReadLocked(tab *browserTabState, source string) {
	if len(b.favicons.pending) >= 128 {
		tab.faviconSource = ""
		b.log.Debug("browser favicon deferred", "cause", "favicon_capacity", "tab_handle", tab.Handle)
		return
	}
	if b.admitOrdinaryMutationLocked(context.Background()) != nil {
		tab.faviconSource = ""
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	read := &faviconRead{ctx: ctx, key: tab.Key, source: source, cancel: cancel}
	tab.faviconRequest = read
	b.favicons.pending = append(b.favicons.pending, read)
	b.pumpFaviconReadsLocked()
}

func (b *browserWiring) pumpFaviconReadsLocked() {
	for b.favicons.running < 4 && len(b.favicons.pending) != 0 {
		read := b.favicons.pending[0]
		b.favicons.pending = b.favicons.pending[1:]
		ctx, finish, err := b.beginOrdinaryWorkLocked(read.ctx)
		if err != nil {
			read.cancel()
			if b.faviconReadCurrentLocked(read) {
				tab := b.tabs[read.key.Handle()]
				tab.faviconRequest, tab.faviconSource = nil, ""
			}
			continue
		}
		read.ctx, read.finish = ctx, finish
		b.favicons.running++
		b.startBrowserSettlement(func() {
			defer func() {
				read.cancel()
				read.finish()
				b.mu.Lock()
				b.favicons.running--
				b.pumpFaviconReadsLocked()
				b.mu.Unlock()
			}()
			b.loadFavicon(read)
		})
	}
}

func (b *browserWiring) faviconReadCurrentLocked(read *faviconRead) bool {
	tab := b.tabs[read.key.Handle()]
	return tab != nil && tab.Key == read.key && !tab.Secure && !tab.Private &&
		tab.faviconRequest == read && tab.faviconSource == read.source
}

// Checked before dispatch, at native admission, and before publication.
func (b *browserWiring) faviconReadAllowed(read *faviconRead) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.admitOrdinaryMutationLocked(read.ctx); err != nil {
		return err
	}
	if !b.faviconReadCurrentLocked(read) {
		return errors.New("favicon source selection changed")
	}
	return nil
}
