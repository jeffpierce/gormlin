package main

import (
	"net/url"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func privatePopupHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func (b *browserWiring) observePrivatePopupOutcome(ev cef.Event) {
	b.mu.Lock()
	opener := b.tabs[ev.Handle]
	var openerID string
	if opener != nil && opener.Private && opener.Key == ev.Key {
		openerID = opener.ID
	}
	b.mu.Unlock()
	args := []any{"module", "browser", "receipt", true, "opener_tab_id", openerID,
		"opener_handle", ev.Handle, "url_host", privatePopupHost(ev.Popup.URL), "cause", ev.Popup.Cause}
	if ev.Popup.Cause == "user_setting" {
		b.log.Info("browser private popup blocked", args...)
		if openerID != "" {
			b.notePrivatePopupBlocked(ev.Handle)
		}
		return
	}
	b.log.Warn("browser private popup refused", args...)
}

// Caller holds b.mu. If the exact opener has already closed, retain the
// private context but deny agent access until an operator chooses otherwise.
func (b *browserWiring) inheritPrivatePopupAccessLocked(tab *browserTabState, p cef.PopupInfo) string {
	var openerID string
	tab.Private = true
	if opener := b.tabs[p.OpenerHandle]; opener != nil && opener.Private && p.OpenerKey.Valid() && opener.Key == p.OpenerKey {
		openerID = opener.ID
		tab.AgentReadable = opener.AgentReadable
	}
	if !tab.AgentReadable {
		b.signalPrivateAccessLocked(tab.ID)
	}
	b.log.Info("browser private tab agent access changed", "module", "browser", "receipt", true,
		"tab_id", tab.ID, "opener_tab_id", openerID, "from", "unset", "to", tab.AgentReadable, "source", "popup_opener")
	return openerID
}
