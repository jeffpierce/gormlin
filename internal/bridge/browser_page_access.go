package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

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

func pagePermissionAction(action seam.BrowserControlAction) bool {
	switch action {
	case BrowserActionPagePermissionAllowOnce, BrowserActionPagePermissionAlways,
		BrowserActionPagePermissionBlock, BrowserActionPagePermissionDismiss:
		return true
	}
	return false
}

type (
	BrowserPagePermission = seam.BrowserPagePermission
	BrowserPopup          = seam.BrowserPopup
)
