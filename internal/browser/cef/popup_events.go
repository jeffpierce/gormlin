//go:build windows || darwin || linux

package cef

// Popup lifecycle events from shim_popup.c. Handle is the opener's tab handle
// (0 when the opener is not a Gormlin tab). Page popups are real windows that
// keep window.opener; Gormlin only tracks them and closes them with the opener.
const (
	EventPopupRequested EventKind = 40
	EventPopupOpened    EventKind = 41
	EventPopupClosed    EventKind = 42
	EventPopupRefused   EventKind = 43
	EventPopupAborted   EventKind = 44
	EventPopupAddress   EventKind = 45
	EventPopupTitle     EventKind = 46
)

// PopupInfo is the decoded payload of a popup event. URL is the raw page URL
// and must be redacted before logging. BrowserID is the popup's native browser
// id (0 for requested and aborted, which precede it).
type PopupInfo struct {
	BrowserID   int64
	PopupID     int64 // requested/aborted: the id CEF scopes to the opener
	URL         string
	Title       string
	UserGesture bool
	Disposition int
	TrackedAt   int // refused: popups already tracked at the cap
}

func decodePopupEvent(kind EventKind, str string, aux int64) PopupInfo {
	switch kind {
	case EventPopupRequested:
		return PopupInfo{PopupID: aux & 0xffffff, UserGesture: aux>>24&1 != 0,
			Disposition: int(aux >> 25 & 0x3f), URL: str}
	case EventPopupRefused:
		return PopupInfo{URL: str, TrackedAt: int(aux)}
	case EventPopupAborted:
		return PopupInfo{PopupID: aux}
	case EventPopupTitle:
		return PopupInfo{BrowserID: aux, Title: str}
	default:
		return PopupInfo{BrowserID: aux, URL: str}
	}
}

func isPopupKind(k EventKind) bool { return k >= EventPopupRequested && k <= EventPopupTitle }

func popupKindName(k EventKind) string {
	switch k {
	case EventPopupRequested:
		return "popup_requested"
	case EventPopupOpened:
		return "popup_opened"
	case EventPopupClosed:
		return "popup_closed"
	case EventPopupRefused:
		return "popup_refused"
	case EventPopupAborted:
		return "popup_aborted"
	case EventPopupAddress:
		return "popup_address"
	case EventPopupTitle:
		return "popup_title"
	}
	return ""
}
