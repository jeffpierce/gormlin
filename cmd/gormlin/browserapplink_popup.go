package main

import (
	"context"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A blank popup (window.open() or window.open('about:blank')) that its opener
// then points at another application's link never showed anything: its
// about:blank document carries the opener's origin. The link is the opener's,
// so it is offered on the opener's tab with the opener's origin, and the popup
// (a tab adopted from the page, or a popup window) is closed. A popup that
// committed a document of its own is kept, and its link is that page's.

// causeAppLinkPopup: a blank popup tab closed for its app link shows its opener.
const causeAppLinkPopup = "app_link_blank_popup"

// blankPopup is a popup an app link found, and what is done with it.
type blankPopup struct {
	decision, cause string
	anchor          cef.Handle // the tab the link is offered on
	tabHandle       cef.Handle // the popup's own tab (adopted); 0 for a popup window
	tabID           string
	browserID       int
	opener          cef.Handle
	openerTabID     string
}

// appLinkAnchor returns the tab the link is offered on. For a popup's main
// frame it decides, and logs, whether the popup is closed; the close runs off
// the event route.
func (b *browserWiring) appLinkAnchor(ev cef.Event) cef.Handle {
	link := ev.AppLink
	if link.PopupHistory == cef.PopupHistoryNone {
		return ev.Handle
	}
	b.mu.Lock()
	p := b.blankPopupLocked(ev.Handle, link)
	b.mu.Unlock()
	b.log.Info("browser app link popup decided", "module", string(seam.ModuleBrowser), "receipt", true,
		"decision", p.decision, "cause", p.cause, "popup_history", link.PopupHistory,
		"popup_browser_id", p.browserID, "popup_handle", p.tabHandle, "popup_tab_id", p.tabID,
		"opener_handle", p.opener, "opener_tab_id", p.openerTabID, "anchor_handle", p.anchor)
	if p.decision != "keep_popup" {
		go b.closeBlankPopup(p)
	}
	return p.anchor
}

// blankPopupLocked reads which popup asked and whether it is closed. handle is
// the popup's own tab when it was adopted as a tab, else its opener's tab.
// Caller holds b.mu.
func (b *browserWiring) blankPopupLocked(handle cef.Handle, link cef.AppLinkRequest) blankPopup {
	p := blankPopup{decision: "keep_popup", anchor: handle, browserID: link.BrowserID, opener: handle}
	tab := b.tabs[handle]
	adopted := tab != nil && tab.NativeBrowserID == link.BrowserID
	if adopted {
		p.tabHandle, p.tabID, p.opener = handle, tab.ID, tab.openerHandle
	}
	opener := b.tabs[p.opener]
	if opener != nil && p.opener != 0 {
		p.openerTabID = opener.ID
	}
	switch {
	case link.PopupHistory != cef.PopupHistoryBlank:
		p.cause = link.PopupHistory // own_document, or unreadable: kept as its own
	case tab == nil:
		p.cause = "event_tab_not_registered"
	case p.openerTabID == "":
		p.cause = "opener_tab_gone"
	case adopted:
		p.decision, p.cause, p.anchor = "close_popup_tab", "never_committed_own_document", p.opener
	case b.popupLocked(int64(link.BrowserID)) != nil:
		p.decision, p.cause = "close_popup_window", "never_committed_own_document"
	default:
		p.cause = "popup_window_not_tracked"
	}
	return p
}

// closeBlankPopup closes the popup. A popup tab that is showing first gives
// way to its opener, where the link's prompt is; it leaves nothing for
// Reopen closed tab, because it never showed a page.
func (b *browserWiring) closeBlankPopup(p blankPopup) {
	ctx, cancel := context.WithTimeout(withVisibilityCause(context.Background(), causeAppLinkPopup), popupTabTimeout)
	defer cancel()
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "decision", p.decision,
		"popup_browser_id", p.browserID, "popup_handle", p.tabHandle, "popup_tab_id", p.tabID,
		"opener_handle", p.opener, "opener_tab_id", p.openerTabID}
	b.mu.Lock()
	var host *cef.Host
	if b.adapter != nil {
		host = b.adapter.host
	}
	showing := p.tabHandle != 0 && b.activeHandle == p.tabHandle
	b.mu.Unlock()
	if host == nil {
		b.log.Info("browser app link popup not closed", append(args, "reason", "browser_shutting_down",
			"effect", "host_shutdown_closes_it")...)
		return
	}
	if p.tabHandle == 0 {
		issued, err := host.ClosePagePopup(p.browserID)
		if err != nil || !issued {
			b.log.Warn("browser app link popup close failed", append(args, "effect", "empty_popup_window_may_stay_open",
				"close_issued", issued, "error", err)...)
			return
		}
		b.log.Info("browser app link popup closing", append(args, "route", "popup_window")...)
		return
	}
	if showing {
		if err := b.switchTab(ctx, p.openerTabID); err != nil {
			b.log.Warn("browser app link opener not shown", append(args, "effect", "prompt_waits_on_a_hidden_tab", "error", err)...)
		}
	}
	if _, err := b.closeTab(ctx, p.tabID); err != nil {
		b.log.Warn("browser app link popup close failed", append(args, "effect", "empty_popup_tab_stays_open", "error", err)...)
		return
	}
	dropped := b.dropClosedTabRecord(p.tabID)
	if dropped {
		b.saveLibrary() // the saved layout carries the closed tabs
	}
	b.log.Info("browser app link popup closed", append(args, "route", "tab", "opener_shown", showing,
		"reopen_record_dropped", dropped)...)
}

// dropClosedTabRecord removes a closed tab's Reopen closed tab record.
func (b *browserWiring) dropClosedTabRecord(tabID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.closedTabs {
		if b.closedTabs[i].ID == tabID {
			b.closedTabs = append(b.closedTabs[:i], b.closedTabs[i+1:]...)
			return true
		}
	}
	return false
}
