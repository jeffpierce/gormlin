package main

import (
	"context"
	"fmt"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

type tabClosePurpose string

const (
	tabClosePage            tabClosePurpose = "page_close"
	tabCloseBlankAppPopup   tabClosePurpose = "blank_app_popup"
	tabCloseSupersededHome  tabClosePurpose = "superseded_internal_home"
	tabCloseAdoptionFailure tabClosePurpose = "popup_adoption_failure"
)

func (b *browserWiring) requestBlankPopupClose(ctx context.Context, key cef.BrowserKey, tabID string) (*tabCloseRequest, error) {
	b.mu.Lock()
	if b.adapter == nil || b.adapter.host == nil {
		b.mu.Unlock()
		return nil, fmt.Errorf("blank popup close host unavailable")
	}
	tab := b.tabs[key.Handle()]
	valid := key.Valid() && tab != nil && tab.ID == tabID && tab.Key == key
	host := b.adapter.host
	active := key.Handle() == b.activeHandle
	b.mu.Unlock()
	if !valid {
		return nil, fmt.Errorf("blank popup close target changed")
	}
	return b.requestTabClosePurpose(ctx, host, key.Handle(), tabID, active, tabCloseBlankAppPopup)
}

// The purpose belongs to the exact native close, not every snapshot which
// happens to have the same retained UI tab ID.
// closeCauseLocked is who or what closed tab, for its recently closed entry:
// the cause of the exact live close request (operator_close, agent_request or
// a host cause such as app_link_popup); else closed_during_cancelled_quit when
// a quit asked every page and was then cancelled; else
// unrequested_native_close, when the page or the native window closed it with
// no close asked of it (a declined request is not the cause of a later close).
// source is the reconcile path's. Caller holds b.mu.
func (b *browserWiring) closeCauseLocked(tab *browserTabState, source string) string {
	if req := b.tabCloses[tab.Handle]; req != nil && !req.terminal && req.key == tab.Key && req.tabID == tab.ID && req.source != "" {
		return req.source
	}
	if source == "quit_cancelled" {
		return closeCauseCancelledQuit
	}
	return closeCauseUnrequestedNative
}

const (
	// closeCauseUnrequestedNative: the tab closed with no close request of
	// ours, so the page itself (window.close) or the native window closed it.
	closeCauseUnrequestedNative = "unrequested_native_close"
	// closeCauseCancelledQuit: a quit asked the page, the page closed, and the
	// quit was then cancelled.
	closeCauseCancelledQuit = "closed_during_cancelled_quit"
)

func (b *browserWiring) omitReopenLocked(tab *browserTabState) bool {
	req := b.tabCloses[tab.Handle]
	return req != nil && !req.terminal && req.key == tab.Key && req.tabID == tab.ID && (req.purpose == tabCloseBlankAppPopup || req.purpose == tabCloseSupersededHome || req.purpose == tabCloseAdoptionFailure)
}

func (b *browserWiring) failTabClose(req *tabCloseRequest, err error) {
	b.mu.Lock()
	if b.tabCloses[req.key.Handle()] == req && !req.terminal {
		req.failure, req.terminal = err, true
		close(req.failed)
	}
	b.mu.Unlock()
	b.log.Warn("browser tab close not started", "module", "browser", "receipt", true,
		"close_id", req.closeID, "tab_id", req.tabID, "browser_key", req.key.String(), "effect", "tab_stays_open")
}
