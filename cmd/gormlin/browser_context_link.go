package main

import (
	"context"
	"net/url"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// openContextLinkTab opens the page menu's "Open link in new tab" target.
// Only an http or https link with a host is opened.
func (b *browserWiring) openContextLinkTab(ev cef.Event) {
	secure := b.tabSecure(ev.Handle)
	parsed, err := url.Parse(ev.LinkURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		b.log.Info("browser context menu tab refused", "module", string(seam.ModuleBrowser),
			"receipt", true, "handle", ev.Handle, "item", causeContextMenuLink,
			"reason", "unsupported_link_url", "url", secureLogURL(secure, ev.LinkURL))
		return
	}
	b.openPageMenuTab(ev.Handle, ev.LinkURL, secure, causeContextMenuLink, secureLogURL(secure, ev.LinkURL))
}

// openPageMenuTab opens target in a new tab for a page menu item chosen in the
// tab at handle; item names the menu item (a visibility cause) and logTarget is
// what receipts may show of target. The person must own input and the tab must
// still be the active one. A CEF menu callback only reports the choice:
// creating a tab may wait on the host queue, so it must not hold the engine
// callback or event fanout. A tab opened from a secure tab is a secure tab.
func (b *browserWiring) openPageMenuTab(handle cef.Handle, target string, secure bool, item, logTarget string) {
	owner := b.ownerSnapshot()
	if owner.State != "human" {
		b.log.Info("browser context menu tab refused", "module", string(seam.ModuleBrowser),
			"receipt", true, "handle", handle, "item", item, "reason", "human_does_not_own_input")
		return
	}
	b.mu.Lock()
	active := b.activeHandle == handle && b.tabs[handle] != nil && !b.shuttingDown
	b.mu.Unlock()
	if !active {
		b.log.Info("browser context menu tab refused", "module", string(seam.ModuleBrowser),
			"receipt", true, "handle", handle, "item", item, "reason", "stale_tab")
		return
	}
	work, finish, err := b.beginOrdinaryWork(context.Background())
	if err != nil {
		return
	}
	b.startBrowserSettlement(func() {
		defer finish()
		ctx, cancel := context.WithTimeout(work, 20*time.Second)
		defer cancel()
		ctx = cef.WithAdditionalInputGuard(ctx, b.ownership.HumanGuard(owner.Revision))
		tabID, err := b.createTabWith(ctx, target, false, tabCreateOptions{secure: secure, cause: item})
		if err != nil {
			b.log.Warn("browser context menu tab failed", "effect", "page_menu_item_not_opened_in_a_new_tab",
				"module", string(seam.ModuleBrowser), "receipt", true, "handle", handle, "item", item,
				"secure", secure, "url", logTarget, "error", err)
			return
		}
		b.log.Info("browser context menu tab opened", "module", string(seam.ModuleBrowser),
			"receipt", true, "source_handle", handle, "item", item, "tab_id", tabID, "secure", secure,
			"url", logTarget)
	})
}
