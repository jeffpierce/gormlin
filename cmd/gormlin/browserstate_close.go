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
	b.withdrawAppLinkPrompts("tab_closed", func(p pendingPagePrompt) bool { return p.handle == ev.Handle })
	b.presentationMu.Lock()
	reconciled, presentationErr := b.reconcileClosedTabExactLocked(ev.Handle, ev.Key, "before_close_event")
	b.presentationMu.Unlock()
	if reconciled {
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
