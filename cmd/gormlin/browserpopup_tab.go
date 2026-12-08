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
		return
	}
	owner.initialActive, owner.initialTabID = b.activeHandle, b.activeTabID
	tab := &browserTabState{ID: tabID, Handle: ev.Handle, Key: key, URL: url, Title: "New tab", Loading: true,
		NativeBrowserID: int(p.BrowserID), openerHandle: p.OpenerHandle, Secure: secure, adoption: owner}
	if opener := b.tabs[p.OpenerHandle]; opener != nil && opener.Key == p.OpenerKey {
		tab.siteAgentOperation = opener.siteAgentOperation
		tab.siteAgentID = opener.siteAgentID
		tab.siteAgentDone = opener.siteAgentDone
	}
	var openerID string
	if private {
		openerID = b.inheritPrivatePopupAccessLocked(tab, p)
	}
	b.tabs[ev.Handle] = tab
	b.insertAdoptedTabLocked(ev.Handle, p.OpenerHandle)
	siteOperation, siteAgent, siteDone := tab.siteAgentOperation, tab.siteAgentID, tab.siteAgentDone
	b.mu.Unlock()
	if siteOperation != "" && siteAgent != "" && !siteOperationEnded(siteDone) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := host.SetServiceWorkerBypass(ctx, ev.Handle, true)
		cancel()
		if err != nil {
			b.log.Warn("browser popup service worker policy unavailable", "module", "browser", "receipt", true,
				"tab_id", tabID, "operation_id", siteOperation, "agent_id", siteAgent,
				"error", err.Error(), "effect", "popup_closed_if_agent_operation_active")
			if !siteOperationEnded(siteDone) {
				host.CloseBrowser(context.Background(), key, cef.CloseVisible)
				return
			}
		} else if siteDone != nil {
			go b.restoreSiteWorkerAfterOperation(ev.Handle, siteOperation, siteDone)
		}
	}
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
		return
	}
	if secure {
		b.logSecureTabCreated(tabID, ev.Handle, causePagePopupTab)
	}
	work, finish, err := b.beginOrdinaryDriver(context.Background())
	if err != nil {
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
