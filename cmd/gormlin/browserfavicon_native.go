package main

import (
	"context"
	"errors"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

// No shared URL cache: authenticated image bytes belong to the browser profile
// that fetched them. Chromium owns HTTP caching inside that profile.
func (b *browserWiring) loadFavicon(read *faviconRead) {
	allowed := func() error { return b.faviconReadAllowed(read) }
	if allowed() != nil || b.adapter == nil || b.adapter.host == nil {
		b.forgetFaviconSource(read)
		return
	}
	ctx, cancel := context.WithTimeout(read.ctx, faviconFetchTimeout)
	defer cancel()
	var png []byte
	var status int
	var err error
	for {
		png, status, err = b.adapter.host.ReadFaviconImage(ctx, read.key, read.source, allowed)
		if !errors.Is(err, cef.ErrHostBusy) {
			break
		}
		select {
		case <-ctx.Done():
			b.forgetFaviconSource(read)
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	if allowed() != nil {
		b.forgetFaviconSource(read)
		return
	}
	if err != nil || status == 0 || faviconStatusRetryable(status) {
		b.log.Debug("browser favicon retryable refusal", "module", string(seam.ModuleBrowser), "tab_handle", read.key.Handle(), "status", status)
		b.forgetFaviconSource(read)
		return
	}
	// Every definitive refusal also publishes an empty asset. No prior image
	// survives a 404, unsupported image, decode refusal, or size refusal.
	if status < 200 || status >= 300 {
		png = nil
	}
	b.applyFetchedFavicon(read, png)
}
