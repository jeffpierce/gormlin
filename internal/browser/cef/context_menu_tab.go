//go:build windows || darwin || linux

package cef

// Page menu items Gormlin opens in a new tab of its own (shim_context_menu.c):
// Chrome's View page source and Gormlin's Search the web. ContextTarget is the
// page address or the whole selected text; a consumer never logs the text.
const (
	EventContextViewSource      EventKind = 26 // SHIM_EV_CONTEXT_VIEW_SOURCE
	EventContextSearchSelection EventKind = 27 // SHIM_EV_CONTEXT_SEARCH_SELECTION
)

// kindNamedElsewhere names the event kinds whose names are kept beside their
// declarations rather than in EventKind.String's switch.
func kindNamedElsewhere(k EventKind) (string, bool) {
	switch {
	case isPopupKind(k):
		return popupKindName(k), true
	case k == EventContextViewSource:
		return "context_view_source", true
	case k == EventContextSearchSelection:
		return "context_search_selection", true
	}
	return "", false
}
