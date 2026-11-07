package main

import "context"

// openExternalURL opens a link or HTML file the OS handed this host in a NEW
// tab, and tells the page to show the Browser stage. No operation asked for the
// tab, so it takes the current owner's label like a page-opened tab does. The
// tab is created hidden when the stage is not on screen; the page's stage-rect
// report then shows it.
func (b *browserWiring) openExternalURL(ctx context.Context, url string) (string, error) {
	tabID, err := b.createTabWith(ctx, url, false, tabCreateOptions{cause: causeOSURLOpen, pageOwner: true})
	if err != nil {
		return "", err
	}
	b.mu.Lock()
	b.externalOpenSeq++
	b.mu.Unlock()
	b.postState()
	return tabID, nil
}
