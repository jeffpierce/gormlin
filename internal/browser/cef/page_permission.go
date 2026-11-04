//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
)

// Page permission events (shim_page_permission.c). The shim holds CEF's
// callback until RespondPagePermission answers it.
const (
	EventPagePermission          EventKind = 47
	EventPagePermissionWithdrawn EventKind = 48
)

// PagePermissionDecision is the answer given to a held request.
type PagePermissionDecision int

const (
	PagePermissionAccept  PagePermissionDecision = 1
	PagePermissionDeny    PagePermissionDecision = 2
	PagePermissionDismiss PagePermissionDecision = 3
)

// PagePermissionRequest is one page's permission ask. Handle on the Event is
// the owning tab (the opener tab for a popup). Names are the permission names
// shared with the stored rules; Origin is scheme://host[:port].
type PagePermissionRequest struct {
	RequestID uint64
	Origin    string
	Names     []string
	Media     bool
	Popup     bool
	// WithdrawCause is set on EventPagePermissionWithdrawn: "page_dismissed"
	// when CEF cancelled the prompt, "browser_closed" when its tab went away.
	WithdrawCause string
}

// Names for CEF_PERMISSION_TYPE_* bits (prompt path), lowest bit first.
var promptPermissionNames = [...]string{
	"ar_session", "camera_pan_tilt_zoom", "camera", "captured_surface_control", "clipboard",
	"top_level_storage_access", "disk_quota", "local_fonts", "location", "hand_tracking",
	"identity_provider", "idle_detection", "microphone", "midi_sysex", "multiple_downloads",
	"notifications", "keyboard_lock", "pointer_lock", "protected_media_identifier",
	"register_protocol_handler", "storage_access", "vr_session", "web_app_installation",
	"window_management", "file_system_access", "local_network_access", "local_network",
	"loopback_network", "sensors",
}

// Names for CEF_MEDIA_PERMISSION_* bits (getUserMedia and screen capture).
var mediaPermissionNames = [...]string{"microphone", "camera", "screen_audio", "screen_capture"}

// PagePermissionNames turns a CEF permission bitmask into stable names. A bit
// this build does not know is named by its position so it still prompts, and
// is stored, per bit.
func PagePermissionNames(mask uint32, media bool) []string {
	table := promptPermissionNames[:]
	if media {
		table = mediaPermissionNames[:]
	}
	var names []string
	for bit := 0; bit < 32; bit++ {
		if mask&(1<<bit) == 0 {
			continue
		}
		if bit < len(table) {
			names = append(names, table[bit])
		} else {
			names = append(names, "permission_bit_"+strconv.Itoa(bit))
		}
	}
	return names
}

//export goCefPagePermissionRequest
func goCefPagePermissionRequest(handle C.int, requestID C.ulonglong, popup C.int,
	media C.int, requested C.uint, origin *C.ushort, originLen C.int, embargo C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.page_permission.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "request_id", uint64(requestID))
		return
	}
	req := PagePermissionRequest{RequestID: uint64(requestID), Origin: decodeUTF16(origin, originLen),
		Names: PagePermissionNames(uint32(requested), media != 0), Media: media != 0, Popup: popup != 0}
	h.log.Info("cef.page_permission.request", "module", moduleBrowser, "receipt", true, "handle", int(handle),
		"request_id", req.RequestID, "origin", req.Origin, "permissions", req.Names, "media", req.Media, "popup", req.Popup,
		"chromium_embargo_data", embargoOutcome(int(embargo)))
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventPagePermission, PagePermission: req})
}

//export goCefPagePermissionWithdrawn
func goCefPagePermissionWithdrawn(handle C.int, requestID C.ulonglong, cause C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.page_permission.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "request_id", uint64(requestID))
		return
	}
	why := map[int]string{1: "page_dismissed", 2: "browser_closed"}[int(cause)]
	h.log.Info("cef.page_permission.withdrawn", "module", moduleBrowser, "receipt", true, "handle", int(handle),
		"request_id", uint64(requestID), "cause", why)
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventPagePermissionWithdrawn,
		PagePermission: PagePermissionRequest{RequestID: uint64(requestID), WithdrawCause: why}})
}

// RespondPagePermission answers a held request on the CEF thread, then sets
// Chromium's own copy as keep says. It returns an error when the request is no
// longer pending (answered, dismissed by the page, or its tab closed).
func (h *Host) RespondPagePermission(requestID uint64, decision PagePermissionDecision, keep ChromiumKeeps) error {
	return h.Do(func() error {
		switch C.shim_page_permission_respond(C.ulonglong(requestID), C.int(decision), C.int(keep)) {
		case 0:
			return fmt.Errorf("%w: request %d", ErrPagePermissionGone, requestID)
		case -1:
			return fmt.Errorf("cef: page permission request %d: Chromium keep mode %d is not defined", requestID, keep)
		}
		return nil
	})
}

// ErrPagePermissionGone is returned by callers that find the request already
// resolved; kept as a sentinel for errors.Is at the wiring layer.
var ErrPagePermissionGone = errors.New("cef: page permission request is no longer pending")
