package main

import (
	"context"
	"net/url"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// A CEF menu callback only reports the user's choice. Creating a tab may wait
// on the host queue, so it must not hold the engine callback or event fanout.
func (b *browserWiring) openContextLinkTab(ev cef.Event) {
	parsed, err := url.Parse(ev.LinkURL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		b.log.Warn("browser context link refused", "module", string(seam.ModuleBrowser),
			"receipt", true, "handle", ev.Handle, "reason", "unsupported_link_url",
			"url", shell.RedactNavigationURL(ev.LinkURL))
		return
	}
	owner := b.ownerSnapshot()
	if owner.State != "human" {
		b.log.Warn("browser context link refused", "module", string(seam.ModuleBrowser),
			"receipt", true, "handle", ev.Handle, "reason", "human_does_not_own_input")
		return
	}
	b.mu.Lock()
	active := b.activeHandle == ev.Handle && b.tabs[ev.Handle] != nil && !b.shuttingDown
	openerSecure := active && b.tabs[ev.Handle].Secure
	b.mu.Unlock()
	if !active {
		b.log.Warn("browser context link refused", "module", string(seam.ModuleBrowser),
			"receipt", true, "handle", ev.Handle, "reason", "stale_tab")
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ctx = cef.WithInputGuard(ctx, b.ownership.HumanGuard(owner.Revision))
		// A link opened from a secure tab stays in the secure profile.
		tabID, err := b.createTabWith(ctx, ev.LinkURL, false, tabCreateOptions{secure: openerSecure})
		if err != nil {
			b.log.Warn("browser context link tab failed", "module", string(seam.ModuleBrowser),
				"receipt", true, "handle", ev.Handle,
				"url", shell.RedactNavigationURL(ev.LinkURL), "error", err)
			return
		}
		b.log.Info("browser context link tab opened", "module", string(seam.ModuleBrowser),
			"receipt", true, "source_handle", ev.Handle, "tab_id", tabID,
			"url", shell.RedactNavigationURL(ev.LinkURL))
	}()
}
