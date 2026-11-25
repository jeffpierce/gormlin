package main

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func (b *browserWiring) routeBeforeClose(ev cef.Event) {
	if !ev.Key.Valid() {
		b.log.Warn("browser close event lacks exact native identity", "module", "browser", "effect", "tab_retained_until_exact_close_fact")
		return
	}
	b.logPopupsClosingWithOpener(ev.Handle)
	b.withdrawAppLinkPrompts(ev.Handle, "tab_closed")
	b.presentationMu.Lock()
	tabID := ""
	if ev.PopupContentClose {
		b.mu.Lock()
		if tab := b.tabs[ev.Handle]; tab != nil && tab.Key == ev.Key {
			tabID = tab.ID
		}
		b.mu.Unlock()
	}
	reconciled, presentationErr := b.reconcileClosedTabExactLocked(ev.Handle, ev.Key, "before_close_event")
	b.presentationMu.Unlock()
	if reconciled {
		if ev.PopupContentClose {
			b.log.Info("browser popup content close", "module", string(seam.ModuleBrowser), "receipt", true,
				"tab_id", tabID, "native_handle", ev.Handle, "browser_key", ev.Key.String(),
				"outcome", "closed", "cause", "cef_before_close_without_host_request")
		}
		b.postState()
		if !b.browserWindowTearingDown() && !b.sessionSaveFenced() {
			b.saveLibrary()
			b.restoreFinalTabIfNone(ev.Handle, "before_close_event")
		}
	}
	b.settleTabCloseKey(ev.Key, "before_close_event", reconciled, presentationErr)
	select {
	case b.adapter.events <- browsertools.HostEvent{Kind: browsertools.HostEventBeforeClose}:
	default:
		b.log.Debug("browser host event dropped (no waiter)", "module", string(seam.ModuleBrowser),
			"kind", browsertools.HostEventBeforeClose)
	}
}
