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
		b.logAdoptionDecision(p, "", "", "refused", "browser_host_unavailable")
		return
	}
	host := b.adapter.host
	b.mu.Unlock()
	key := ev.Key
	if !key.Valid() {
		key, _ = host.BrowserKey(ev.Handle)
	}
	secure := p.Context == cef.SecureContext
	classified := p.Context == cef.ContentContext
	if secure {
		b.secure.mu.Lock()
		classified = p.Generation.Valid() && p.Generation == b.secure.generation && b.secure.mode != ""
		b.secure.mu.Unlock()
	}
	if !key.Valid() || !classified {
		b.mu.Lock()
		openerID := b.tabIDLocked(p.OpenerHandle)
		b.mu.Unlock()
		b.logAdoptionDecision(p, openerID, "", "refused", "native_profile_identity_unavailable")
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
	openerID := b.tabIDLocked(p.OpenerHandle)
	if b.tabs[ev.Handle] != nil {
		b.mu.Unlock()
		b.logAdoptionDecision(p, openerID, "", "refused", "tab_handle_already_registered")
		return
	}
	owner.initialActive, owner.initialTabID = b.activeHandle, b.activeTabID
	b.tabs[ev.Handle] = &browserTabState{ID: tabID, Handle: ev.Handle, Key: key, URL: url, Title: "New tab", Loading: true,
		NativeBrowserID: int(p.BrowserID), openerHandle: p.OpenerHandle, Secure: secure, adoption: owner}
	b.insertAdoptedTabLocked(ev.Handle, p.OpenerHandle)
	b.mu.Unlock()
	b.logAdoptionDecision(p, openerID, tabID, "tab", "cef_popup_adopted", "browser_key", key.String(), "matched_by", p.MatchedBy)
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

func (b *browserWiring) logAdoptionDecision(p cef.PopupInfo, openerID, tabID, outcome, cause string, attrs ...any) {
	if p.ExtensionAPI != "" {
		if outcome == "tab" {
			outcome, cause = "adopted", "original_chromium_tab_projected"
		}
		b.log.Info("browser extension create decision", append([]any{"module", string(seam.ModuleBrowser), "receipt", true,
			"extension_id", p.ExtensionID, "api", p.ExtensionAPI, "outcome", outcome, "cause", cause,
			"tab_id", p.ExtensionTabID, "window_id", p.ExtensionWindowID, "cef_browser_id", p.BrowserID,
			"strip_tab_id", tabID}, attrs...)...)
		return
	}
	b.log.Info("browser popup decision", append(popupDecisionArgs(p, openerID, tabID, outcome, cause), attrs...)...)
}

func popupDecisionArgs(p cef.PopupInfo, openerID, tabID, outcome, cause string) []any {
	return []any{"module", string(seam.ModuleBrowser), "receipt", true, "outcome", outcome, "cause", cause,
		"opener_handle", p.OpenerHandle, "opener_tab_id", openerID, "popup_id", p.PopupID,
		"tab_id", tabID, "source", p.Source, "user_gesture", p.UserGesture,
		"disposition", cef.DispositionName(p.Disposition)}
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
