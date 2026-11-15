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
