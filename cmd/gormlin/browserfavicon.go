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
// address is never handed to the shell: the browser fetches it (loadFavicon) and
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
	if tab == nil || (ev.Key.Valid() && ev.Key != tab.Key) || tab.faviconSource == icon {
		b.mu.Unlock()
		return
	}
	tab.faviconSource = icon
	b.cancelFaviconReadLocked(tab)
	secureURL, secure := tab.URL, tab.Secure
	if secure || tab.Private {
		icon = "" // the host never fetches an icon for a secure tab (it would leave the secure profile)
	}
	changed := tab.FaviconURL != ""
	tab.FaviconURL = cef.ReplaceFaviconAsset(tab.FaviconURL, nil)
	if icon != "" {
		b.startFaviconReadLocked(tab, icon)
	}
	b.mu.Unlock()
	if secure { // the host's own skip, on every secure page load: nobody's request was refused, so not a WARN
		b.log.Debug("browser.secure.favicon_skipped", "module", string(seam.ModuleBrowser),
			"origin", secureOrigin(secureURL), "cause", causeSecureStoreRefused)
	}
	if changed {
		b.log.Debug("browser favicon cleared", "module", string(seam.ModuleBrowser), "tab_handle", ev.Handle)
		b.postState()
	}
}

// applyFetchedFavicon shows a fetched icon on its tab, unless the tab has
// since been closed or has reported a different icon.
func (b *browserWiring) applyFetchedFavicon(read *faviconRead, png []byte) {
	b.mu.Lock()
	tab := b.tabs[read.key.Handle()]
	current := b.admitOrdinaryMutationLocked(read.ctx) == nil && b.faviconReadCurrentLocked(read)
	if current {
		tab.FaviconURL = cef.ReplaceFaviconAsset(tab.FaviconURL, png)
	}
	b.mu.Unlock()
	if !current {
		b.log.Debug("browser favicon dropped, tab moved on", "module", string(seam.ModuleBrowser), "tab_handle", read.key.Handle())
		return
	}
	b.postState()
}

// forgetFaviconSource clears the icon a tab is waiting on after its fetch
// failed for a cause a retry may lift, so the tab's next report of that address
// fetches again. An image still shown belongs to an earlier address and goes
// with it, so the chrome shows its placeholder.
func (b *browserWiring) forgetFaviconSource(read *faviconRead) {
	b.mu.Lock()
	tab := b.tabs[read.key.Handle()]
	if !b.faviconReadCurrentLocked(read) {
		b.mu.Unlock()
		return
	}
	changed := tab.FaviconURL != ""
	tab.faviconSource = ""
	tab.FaviconURL = cef.ReplaceFaviconAsset(tab.FaviconURL, nil)
	b.cancelFaviconReadLocked(tab)
	b.mu.Unlock()
	if changed {
		b.postState()
	}
}

// forgetFaviconOnOriginChangeLocked drops a tab's icon when it navigates to
// another address, so the previous document's icon does not stay on the new page
// until CEF reports the new one.
func (b *browserWiring) forgetFaviconOnOriginChangeLocked(tab *browserTabState, address string) {
	if tab.faviconSource == "" {
		return
	}
	next, nextErr := url.Parse(address)
	prev, prevErr := url.Parse(tab.URL)
	if nextErr == nil && prevErr == nil && next.String() == prev.String() {
		return
	}
	tab.FaviconURL = cef.ReplaceFaviconAsset(tab.FaviconURL, nil)
	tab.faviconSource = ""
	b.cancelFaviconReadLocked(tab)
}
