package main

import (
	"net/url"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxFaviconURLBytes bounds an icon address the chrome will be handed.
const maxFaviconURLBytes = 2048

// validFaviconURL reports why an icon address is refused, or "" when the
// chrome may load it. Only http and https icons are loaded: a data:, file: or
// script-bearing address from a page is never handed to the app shell.
func validFaviconURL(raw string) string {
	if len(raw) > maxFaviconURLBytes {
		return "too_long"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "unparseable"
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "scheme_not_http"
	}
	return ""
}

// observeFavicon records the icon CEF reported for a tab. An empty or refused
// address clears the icon, so the chrome shows its placeholder.
func (b *browserWiring) observeFavicon(ev cef.Event) {
	icon, refusal := ev.FaviconURL, ""
	if ev.FaviconUnreadable {
		b.log.Warn("browser favicon list unreadable", "module", string(seam.ModuleBrowser), "tab_handle", ev.Handle)
	} else if icon != "" {
		if refusal = validFaviconURL(icon); refusal != "" {
			b.log.Warn("browser favicon refused", "module", string(seam.ModuleBrowser), "tab_handle", ev.Handle, "reason", refusal)
		}
	}
	if refusal != "" || ev.FaviconUnreadable {
		icon = ""
	}
	b.mu.Lock()
	tab := b.tabs[ev.Handle]
	changed := tab != nil && tab.FaviconURL != icon
	if changed {
		tab.FaviconURL = icon
	}
	b.mu.Unlock()
	if !changed {
		return
	}
	b.log.Debug("browser favicon changed", "module", string(seam.ModuleBrowser), "tab_handle", ev.Handle, "has_icon", icon != "")
	b.postState()
}

// forgetFaviconOnOriginChangeLocked drops a tab's icon when it navigates to
// another host, so the previous site's icon does not stay on the new page
// until CEF reports the new one.
func (b *browserWiring) forgetFaviconOnOriginChangeLocked(tab *browserTabState, address string) {
	if tab.FaviconURL == "" {
		return
	}
	next, nextErr := url.Parse(address)
	prev, prevErr := url.Parse(tab.URL)
	if nextErr == nil && prevErr == nil && next.Host == prev.Host {
		return
	}
	tab.FaviconURL = ""
}
