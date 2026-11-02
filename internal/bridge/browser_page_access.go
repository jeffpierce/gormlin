package bridge

// Page access actions: the operator's answer to a web page's permission
// request, and removal of a stored decision. They carry RequestID (the
// pending request) or Origin and Permission (the stored rule).
const (
	BrowserActionPagePermissionAllowOnce = "page_permission_allow_once"
	BrowserActionPagePermissionAlways    = "page_permission_always"
	BrowserActionPagePermissionBlock     = "page_permission_block"
	BrowserActionPagePermissionDismiss   = "page_permission_dismiss"
	BrowserActionPagePermissionForget    = "page_permission_forget"
)

func pagePermissionAction(action string) bool {
	switch action {
	case BrowserActionPagePermissionAllowOnce, BrowserActionPagePermissionAlways,
		BrowserActionPagePermissionBlock, BrowserActionPagePermissionDismiss:
		return true
	}
	return false
}

// BrowserPagePermission is one page permission request waiting on the
// operator, anchored to its tab. Origin is scheme://host[:port]; Permissions
// are the stable names also used by stored rules.
type BrowserPagePermission struct {
	ID          string   `json:"id"`
	TabID       string   `json:"tab_id"`
	Origin      string   `json:"origin"`
	Permissions []string `json:"permissions"`
	Media       bool     `json:"media,omitempty"`
	Popup       bool     `json:"popup,omitempty"`
}

// BrowserPopup is one open page popup window and the tab that opened it. It
// is closed when that tab closes. URL is redacted; OpenerTabID is empty when
// the opener was itself not a Gormlin tab.
type BrowserPopup struct {
	ID          int64  `json:"id"`
	OpenerTabID string `json:"opener_tab_id,omitempty"`
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
}
