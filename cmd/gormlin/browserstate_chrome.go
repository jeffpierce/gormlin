package main

import cef "github.com/jeffpierce/gormlin/internal/browser/cef"

// routeChromeEvent handles the keyboard, download and find-in-page events and
// reports whether it consumed the event.
func (b *browserWiring) routeChromeEvent(ev cef.Event) bool {
	switch ev.Kind {
	case cef.EventKeyboard:
		b.routeKeyboardShortcut(ev)
	case cef.EventFavicon:
		b.observeFavicon(ev)
	case cef.EventDownload:
		b.observeDownload(ev)
	case cef.EventFindResult:
		b.observeFindResult(ev)
	default:
		return b.routePageAccessEvent(ev)
	}
	return true
}

// addChromeState adds the downloads list and find state to the posted browser state.
func (b *browserWiring) addChromeState(state map[string]any) {
	state["downloads"] = b.chrome.downloadsCopy()
	state["find"] = b.chrome.findCopy()
	state["page_zoom"] = b.chrome.zoom
	state["page_permissions"], state["popups"], state["page_permission_rules"] = b.pageAccessLocked()
}
