package main

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// A popup window's app link is asked, and its rule stored, for the popup's own
// site; the link's event names the opener's tab. A blank popup's is its opener's.
func TestAppLinkAsksForTheSiteThatLinked(t *testing.T) {
	b, _ := secureProbe(t)
	var opener cef.Handle
	for h, tab := range b.tabs {
		if !tab.Secure {
			opener = h
			tab.URL, tab.NativeBrowserID = "https://opener.test/x", 4
		}
	}
	b.pageAccess.popups = []openPopup{{opener: opener, context: cef.ContentContext, BrowserPopup: bridge.BrowserPopup{ID: testPopupID, URL: "https://popup.test/y"}}}
	for _, c := range []struct {
		browser int
		history string
		url     string
		popup   int
	}{
		{4, cef.PopupHistoryNone, "https://opener.test/x", 0},
		{testPopupID, cef.PopupHistoryBlank, "https://opener.test/x", 0},
		{testPopupID, cef.PopupHistoryOwn, "https://popup.test/y", testPopupID},
		{testPopupID, cef.PopupHistoryNone, "https://popup.test/y", testPopupID}, // a frame inside the popup
		{77, cef.PopupHistoryOwn, "", 77},
	} {
		b.mu.Lock()
		url, popup := b.appLinkPageLocked(b.tabs[opener], cef.AppLinkRequest{BrowserID: c.browser, PopupHistory: c.history})
		b.mu.Unlock()
		if url != c.url || popup != c.popup {
			t.Fatalf("browser %d history %q asks as %q popup %d, want %q popup %d", c.browser, c.history, url, popup, c.url, c.popup)
		}
	}
}

// Each app-link prompt lasts as long as the page that asked, not its opener's.
func TestAppLinkPromptLeavesWithItsOwnPage(t *testing.T) {
	b, _ := secureProbe(t)
	reset := func() {
		b.pageAccess.prompts = []pendingPagePrompt{
			{requestID: 1, handle: 2, appLink: "mailto:a@b.test", prompt: bridge.BrowserPagePermission{Origin: "https://opener.test"}},
			{requestID: 2, handle: 2, popupID: testPopupID, appLink: "mailto:a@b.test", prompt: bridge.BrowserPagePermission{Origin: "https://popup.test"}},
			{requestID: 3, handle: 2, popupID: testPopupID, prompt: bridge.BrowserPagePermission{Origin: "https://popup.test"}}, // CEF's own, settled by CEF
		}
	}
	popup := func(kind cef.EventKind, url string) cef.Event {
		return cef.Event{Handle: 2, Kind: kind, Popup: cef.PopupInfo{BrowserID: testPopupID, URL: url}}
	}
	for _, c := range []struct {
		name string
		ev   cef.Event
		want []uint64
	}{
		{"popup stays on its site", popup(cef.EventPopupAddress, "https://popup.test/z"), []uint64{1, 2, 3}},
		{"popup goes to another site", popup(cef.EventPopupAddress, "https://else.test/"), []uint64{1, 3}},
		{"popup closes", popup(cef.EventPopupClosed, ""), []uint64{1, 3}},
	} {
		reset()
		b.observePopup(c.ev)
		var got []uint64
		for _, p := range b.pageAccess.prompts {
			got = append(got, p.requestID)
		}
		if len(got) != len(c.want) || got[1] != c.want[1] {
			t.Fatalf("%s: prompts %v, want %v", c.name, got, c.want)
		}
	}
}
