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
	BrowserActionPagePermissionReconcile = "page_permission_reconcile"
	BrowserActionPagePermissionForget    = "page_permission_forget"
	// BrowserActionOpenLocationSettings opens the operating system's location
	// settings from the note under a location prompt; it carries nothing.
	BrowserActionOpenLocationSettings = "open_location_settings"
)

func pagePermissionAction(action seam.BrowserControlAction) bool {
	switch action {
	case BrowserActionPagePermissionAllowOnce, BrowserActionPagePermissionAlways,
		BrowserActionPagePermissionBlock, BrowserActionPagePermissionDismiss, BrowserActionPagePermissionReconcile:
		return true
	}
	return false
}

type (
	BrowserPagePermission = seam.BrowserPagePermission
	BrowserPopup          = seam.BrowserPopup
)

// Page JavaScript dialog actions: the operator's answer to the alert, confirm,
// prompt or beforeunload dialog a page is blocked in. They carry RequestID (the
// dialog's id); js_dialog_accept carries a prompt's input in Text.
const (
	BrowserActionJSDialogAccept  = "js_dialog_accept"
	BrowserActionJSDialogDismiss = "js_dialog_dismiss"
)

func jsDialogAction(action seam.BrowserControlAction) bool {
	return action == BrowserActionJSDialogAccept || action == BrowserActionJSDialogDismiss
}

type BrowserJSDialog = seam.BrowserJSDialog
