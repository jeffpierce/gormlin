package main

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

func (b *browserWiring) routeBeforeClose(ev cef.Event) {
	b.logPopupsClosingWithOpener(ev.Handle)
	b.withdrawAppLinkPrompts(ev.Handle, "tab_closed")
	b.presentationMu.Lock()
	reconciled, presentationErr := b.reconcileClosedTabLocked(ev.Handle, "before_close_event")
	b.presentationMu.Unlock()
	if reconciled && !b.browserWindowTearingDown() {
		b.postState()
		b.saveLibrary()
		b.restoreFinalTabIfNone(ev.Handle, "before_close_event")
	}
	b.settleTabClose(ev.Handle, "before_close_event", reconciled, presentationErr) // a close the page was asked for
	select {
	case b.adapter.events <- browsertools.HostEvent{Kind: browsertools.HostEventBeforeClose}:
	default:
		b.log.Debug("browser host event dropped (no waiter)", "module", string(seam.ModuleBrowser),
			"kind", browsertools.HostEventBeforeClose)
	}
}
