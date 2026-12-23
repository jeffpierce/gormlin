//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"unicode/utf16"
	"unsafe"
)

// Page JavaScript dialog events (shim_jsdialog.c). The shim holds CEF's
// callback until RespondJSDialog answers it. Go-only kinds: never SHIM_EV codes.
const (
	EventJSDialog      EventKind = 61
	EventJSDialogReset EventKind = 62
)

// JSDialogKind names the dialog a page raised. These spellings are the wire's.
type JSDialogKind string

const (
	JSDialogAlert        JSDialogKind = "alert"
	JSDialogConfirm      JSDialogKind = "confirm"
	JSDialogPrompt       JSDialogKind = "prompt"
	JSDialogBeforeUnload JSDialogKind = "beforeunload"
)

var jsDialogKinds = map[int]JSDialogKind{1: JSDialogAlert, 2: JSDialogConfirm, 3: JSDialogPrompt, 4: JSDialogBeforeUnload}

// JSDialogRequest is one dialog a page is blocked in. Handle on the Event is
// the owning tab (the opener tab for a popup). MessageUnits is the page's full
// message length in UTF-16 units; Message and DefaultText are bounded copies.
type JSDialogRequest struct {
	DialogID     uint64
	Kind         JSDialogKind
	PageURL      string // the main-frame address of the browser that asks
	Origin       string
	Message      string
	MessageUnits int
	DefaultText  string
	Popup        bool
	Secure       bool
	// PopupID is a popup's own native browser id, 0 for a tab.
	PopupID int
	// OperatorClose: the operator closed the popup's window and this
	// beforeunload is that close asking. Carried from the native close request.
	OperatorClose bool
	// Reload is set for beforeunload when the page is being reloaded, not left.
	Reload bool
	// ResetCause is set on EventJSDialogReset: "reset" when CEF cancelled the
	// dialog (navigation, renderer gone), "closed" when CEF closed it itself,
	// "browser_closed" when its tab went away.
	ResetCause string
}

//export goCefJSDialogRaised
func goCefJSDialogRaised(handle C.int, dialogID C.ulonglong, kind C.int, popupID C.int, operatorClose C.int, reload C.int, secure C.int,
	page *C.ushort, pageLen C.int, origin *C.ushort, originLen C.int, message *C.ushort, messageLen C.int, messageFull C.int,
	defaultText *C.ushort, defaultLen C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.jsdialog.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "dialog_id", uint64(dialogID))
		return
	}
	req := JSDialogRequest{DialogID: uint64(dialogID), Kind: jsDialogKinds[int(kind)], PageURL: decodeUTF16(page, pageLen), Origin: decodeUTF16(origin, originLen),
		Message: decodeUTF16(message, messageLen), MessageUnits: int(messageFull), DefaultText: decodeUTF16(defaultText, defaultLen),
		Popup: popupID != 0, PopupID: int(popupID), OperatorClose: operatorClose != 0, Reload: reload != 0, Secure: secure != 0}
	h.log.Debug("cef.jsdialog.raised", "module", moduleBrowser, "handle", int(handle), "dialog_id", req.DialogID,
		"kind", string(req.Kind), "popup", req.Popup, "popup_browser_id", req.PopupID, "operator_close", req.OperatorClose, "message_units", req.MessageUnits)
	ev := Event{Handle: Handle(handle), Kind: EventJSDialog, JSDialog: req}
	h.rememberJSDialog(ev)
	h.dispatchEvent(ev)
}

//export goCefJSDialogReset
func goCefJSDialogReset(handle C.int, dialogID C.ulonglong, cause C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.jsdialog.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "dialog_id", uint64(dialogID))
		return
	}
	why := map[int]string{1: "reset", 2: "closed", 3: "browser_closed", 4: "quit_declined", 5: "sign_out_leave"}[int(cause)]
	h.forgetJSDialog(uint64(dialogID))
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventJSDialogReset,
		JSDialog: JSDialogRequest{DialogID: uint64(dialogID), ResetCause: why}})
}

// RespondJSDialog answers a held dialog on the CEF thread: accept is OK, text is
// the prompt's input. It returns ErrJSDialogGone when the dialog is no longer
// pending (answered, reset by navigation, or its tab closed).
func (h *Host) RespondJSDialog(dialogID uint64, accept bool, text string) error {
	units := utf16.Encode([]rune(text))
	return h.doDuringShutdown(context.Background(), func() error {
		var ptr *C.ushort
		if len(units) > 0 {
			ptr = (*C.ushort)(unsafe.Pointer(&units[0]))
		}
		okInt := C.int(0)
		if accept {
			okInt = 1
		}
		if C.shim_jsdialog_respond(C.ulonglong(dialogID), okInt, ptr, C.int(len(units))) == 0 {
			return fmt.Errorf("%w: dialog %d", ErrJSDialogGone, dialogID)
		}
		h.forgetJSDialog(dialogID)
		return nil
	})
}

// ErrJSDialogGone is returned when the dialog was already resolved; kept as a
// sentinel for errors.Is at the wiring layer.
var ErrJSDialogGone = errors.New("cef: page JavaScript dialog is no longer pending")

// PageFocusOwner reports who holds native keyboard focus for a page tab and, when
// release is set, moves it from the page view to the shell (Linux X focus; other
// platforms report "unavailable"). The names are receipt vocabulary.
func (h *Host) PageFocusOwner(handle Handle, release bool) (before, after string, err error) {
	err = h.doDuringShutdown(context.Background(), func() error {
		rel := C.int(0)
		if release {
			rel = 1
		}
		r := int(C.shim_linux_page_focus(C.int(handle), rel))
		switch {
		case r < 0:
			before, after = "unavailable", "unavailable"
		default:
			before, after = "shell_or_other", "shell_or_other"
			if r&1 != 0 {
				before = "page_view"
			}
			if !release {
				after = before
			} else if r&2 != 0 {
				after = "page_view"
			}
		}
		return nil
	})
	return before, after, err
}

// SetPageInput turns a page view's pointer input off while a dialog blocks it
// (Linux: X sends keys to the window under the pointer, so with the pointer over
// the page view the dialog's Esc/Enter/Tab never reach the shell) and back on.
// It reports whether it applied; other platforms and owner-mode tabs report false.
func (h *Host) SetPageInput(handle Handle, enabled bool) (applied bool, err error) {
	err = h.doDuringShutdown(context.Background(), func() error {
		on := C.int(0)
		if enabled {
			on = 1
		}
		applied = C.shim_linux_page_input(C.int(handle), on) == 1
		return nil
	})
	return applied, err
}
