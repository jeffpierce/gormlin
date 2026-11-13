package main

import (
	"log/slog"
	"net/url"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// faviconListWarned makes the unreadable-icon-list WARN fire once per process.
var faviconListWarned diag.Transition

// maxFaviconURLBytes bounds an icon address the host will fetch.
const maxFaviconURLBytes = 2048

// validFaviconURL reports why an icon address is refused, or "" when the
// host may fetch it. Only http and https icons are fetched; the address itself
// is never handed to the app shell.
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

// observeFavicon records the icon CEF reported for a tab. The page-reported
// address is never handed to the shell: the host fetches it (loadFavicon) and
// the tab shows the fetched image. An empty, refused or unreadable report
// clears the icon, so the chrome shows its placeholder.
func (b *browserWiring) observeFavicon(ev cef.Event) {
	icon, refusal := ev.FaviconURL, ""
	if ev.FaviconUnreadable {
		// A Gormlin defect (missing libcef export or failed read), not page input: warn once per process.
		faviconListWarned.Fail(b.log, slog.LevelWarn, "list", "favicon_list_unreadable", "browser favicon list unreadable", "module", string(seam.ModuleBrowser), "tab_handle", ev.Handle,
			"effect", "tab_icons_not_shown")
	} else if icon != "" {
		if refusal = validFaviconURL(icon); refusal != "" {
			b.log.Debug("browser favicon refused", "module", string(seam.ModuleBrowser), "tab_handle", ev.Handle, "reason", refusal)
		}
	}
	if refusal != "" || ev.FaviconUnreadable {
		icon = ""
	}
	b.mu.Lock()
	tab := b.tabs[ev.Handle]
	if tab == nil || tab.faviconSource == icon {
		b.mu.Unlock()
		return
	}
	tab.faviconSource = icon
	secureURL, secure := tab.URL, tab.Secure
	if secure {
		icon = "" // the host never fetches an icon for a secure tab (it would leave the secure profile)
	}
	changed := icon == "" && tab.FaviconURL != ""
	if icon == "" {
		tab.FaviconURL = ""
	}
	b.mu.Unlock()
	if secure { // the host's own skip, on every secure page load: nobody's request was refused, so not a WARN
		b.log.Debug("browser.secure.favicon_skipped", "module", string(seam.ModuleBrowser),
			"origin", secureOrigin(secureURL), "cause", causeSecureStoreRefused)
	}
	if icon != "" {
		go b.loadFavicon(ev.Handle, icon, func(dataURL string) { b.applyFetchedFavicon(ev.Handle, icon, dataURL) })
	}
	if changed {
		b.log.Debug("browser favicon cleared", "module", string(seam.ModuleBrowser), "tab_handle", ev.Handle)
		b.postState()
	}
}

// applyFetchedFavicon shows a fetched icon on its tab, unless the tab has
// since been closed or has reported a different icon.
func (b *browserWiring) applyFetchedFavicon(handle cef.Handle, source, dataURL string) {
	b.mu.Lock()
	tab := b.tabs[handle]
	current := tab != nil && tab.faviconSource == source
	if current {
		tab.FaviconURL = dataURL
	}
	b.mu.Unlock()
	if !current {
		b.log.Debug("browser favicon dropped, tab moved on", "module", string(seam.ModuleBrowser), "tab_handle", handle)
		return
	}
	b.postState()
}

// forgetFaviconSource clears the icon a tab is waiting on after its fetch
// failed for a cause a retry may lift, so the tab's next report of that address
// fetches again. An image still shown belongs to an earlier address and goes
// with it, so the chrome shows its placeholder.
func (b *browserWiring) forgetFaviconSource(handle cef.Handle, source string) {
	b.mu.Lock()
	tab := b.tabs[handle]
	if tab == nil || tab.faviconSource != source {
		b.mu.Unlock()
		return
	}
	changed := tab.FaviconURL != ""
	tab.faviconSource, tab.FaviconURL = "", ""
	b.mu.Unlock()
	if changed {
		b.postState()
	}
}

// forgetFaviconOnOriginChangeLocked drops a tab's icon when it navigates to
// another host, so the previous site's icon does not stay on the new page
// until CEF reports the new one.
func (b *browserWiring) forgetFaviconOnOriginChangeLocked(tab *browserTabState, address string) {
	if tab.faviconSource == "" {
		return
	}
	next, nextErr := url.Parse(address)
	prev, prevErr := url.Parse(tab.URL)
	if nextErr == nil && prevErr == nil && next.Host == prev.Host {
		return
	}
	tab.FaviconURL, tab.faviconSource = "", ""
}
