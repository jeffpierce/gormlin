package main

import (
	"context"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const popupTabTimeout = 20 * time.Second

// Native readback, not a surviving opener projection, determines the profile.
func (b *browserWiring) adoptPopupTab(ev cef.Event) {
	p := ev.Popup
	b.mu.Lock()
	if b.adapter == nil || b.adapter.host == nil {
		b.mu.Unlock()
		cef.LogPopupTabProjection(b.log, ev, "refused", "browser_adapter_unavailable")
		return
	}
	host := b.adapter.host
	b.mu.Unlock()
	key := ev.Key
	if !key.Valid() {
		key, _ = host.BrowserKey(ev.Handle)
	}
	secure := p.Context == cef.SecureContext
	private := p.Context == cef.PrivateContext
	classified := p.Context == cef.ContentContext || private
	if secure {
		b.secure.mu.Lock()
		classified = p.Generation.Valid() && p.Generation == b.secure.generation && b.secure.mode != ""
		b.secure.mu.Unlock()
	}
	if !key.Valid() || !classified || (p.PrivateOpener && !private) {
		cef.LogPopupTabProjection(b.log, ev, "refused", "native_profile_identity_unavailable")
		b.log.Warn("browser popup tab adoption retained outside tab projection", "module", "browser", "receipt", true,
			"reason", "native_profile_identity_unavailable", "effect", "exact_native_owner_retained")
		if p.PrivateOpener {
			b.observePrivatePopupOutcome(cef.Event{Handle: p.OpenerHandle, Key: p.OpenerKey,
				Popup: cef.PopupInfo{Cause: "private_context_readback_failed", URL: p.URL}})
		}
		if key.Valid() {
			host.CloseBrowser(context.Background(), key, cef.CloseVisible)
		}
		return
	}
	b.persistence.mu.Lock()
	preparation := b.persistence.preparation
	startedClosing := preparation != nil && !preparation.declined
	b.persistence.mu.Unlock()
	background := p.Disposition == cef.DispositionNewBackgroundTab
	tabID := string(seam.NewOpaqueID())
	url := p.URL
	if url == "" {
		url = "about:blank"
	}
	owner := &browserPopupAdoption{host: host, key: key, tabID: tabID, background: background, secure: secure,
		initialPreparation: preparation, startedClosing: startedClosing}
	owner.activation.host, owner.activation.activeID = host, tabID
	b.mu.Lock()
	stopping := b.shuttingDown
	if b.tabs[ev.Handle] != nil {
		b.mu.Unlock()
		cef.LogPopupTabProjection(b.log, ev, "refused", "tab_handle_already_projected")
		return
	}
	owner.initialActive, owner.initialTabID = b.activeHandle, b.activeTabID
	tab := &browserTabState{ID: tabID, Handle: ev.Handle, Key: key, URL: url, Title: "New tab", Loading: true,
		NativeBrowserID: int(p.BrowserID), openerHandle: p.OpenerHandle, Secure: secure, adoption: owner}
	var openerID string
	if p.PrivateOpener {
		openerID = b.inheritPrivatePopupAccessLocked(tab, p)
	} else if private {
		b.initializePrivateTabLocked(tab)
	}
	b.tabs[ev.Handle] = tab
	b.insertAdoptedTabLocked(ev.Handle, p.OpenerHandle)
	b.mu.Unlock()
	cef.LogPopupTabProjection(b.log, ev, "opened_as_tab", "tab_registered")
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "route", "tab_adopted",
		"tab_id", tabID, "browser_key", key.String(), "background", background, "secure", secure,
		"private", private, "target_url", tabLogURL(private, secure, p.URL)}
	b.log.Info("browser popup tab registered", args...)
	if p.PrivateOpener {
		b.log.Info("browser private popup opened", "module", "browser", "receipt", true,
			"opener_tab_id", openerID, "tab_id", tabID, "url_host", privatePopupHost(p.URL), "elapsed_ms", p.ElapsedMS)
	}
	b.postState()
	if stopping || b.browserWindowTearingDown() {
		cef.LogPopupTabProjection(b.log, ev, "presentation_deferred", "window_tearing_down")
		return
	}
	if secure {
		b.logSecureTabCreated(tabID, ev.Handle, causePagePopupTab)
	}
	work, finish, err := b.beginOrdinaryDriver(context.Background())
	if err != nil {
		cef.LogPopupTabProjection(b.log, ev, "presentation_deferred", "ordinary_driver_unavailable")
		return
	} // native child stays retained; no new post-Stay epoch
	b.startBrowserSettlement(func() { defer finish(); b.presentAdoptedTab(work, owner) })
}

// Opener identity is only strip ordering; it is never profile authority.
func (b *browserWiring) insertAdoptedTabLocked(handle, opener cef.Handle) {
	at := len(b.tabOrder)
	for i, candidate := range b.tabOrder {
		if candidate != opener {
			continue
		}
		for at = i + 1; at < len(b.tabOrder); at++ {
			if tab := b.tabs[b.tabOrder[at]]; tab == nil || tab.openerHandle != opener {
				break
			}
		}
		break
	}
	b.tabOrder = append(b.tabOrder, 0)
	copy(b.tabOrder[at+1:], b.tabOrder[at:])
	b.tabOrder[at] = handle
	b.pinnedFirstLocked()
}
