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
	PopupID   int // a popup's own native browser id, 0 for a tab
	Profile   PagePermissionProfile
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
func goCefPagePermissionRequest(handle C.int, requestID C.ulonglong, popupID C.int,
	media C.int, requested C.uint, origin *C.ushort, originLen C.int, embargo C.int,
	epoch C.ulonglong, browser C.ulonglong, profile C.ulonglong, kind C.int) C.int {
	owner, live := nativeHosts.Load(uint64(epoch))
	if !live {
		slog.Warn("cef.page_permission.no_active_host", "cause", "no_active_host", "effect", "exact_native_callback_cancel_required", "module", moduleBrowser, "request_id", uint64(requestID))
		return 0 // native retains disposition and cancels this exact callback
	}
	h := owner.(*Host)
	req := PagePermissionRequest{RequestID: uint64(requestID), Origin: decodeUTF16(origin, originLen),
		Names: PagePermissionNames(uint32(requested), media != 0), Media: media != 0, Popup: popupID != 0, PopupID: int(popupID),
		Profile: permissionProfile(uint64(epoch), uint64(browser), uint64(profile), int(kind), Handle(handle))}
	h.log.Info("cef.page_permission.request", "module", moduleBrowser, "receipt", true, "handle", int(handle),
		"request_id", req.RequestID, "origin", req.Origin, "permissions", req.Names, "media", req.Media, "popup", req.Popup, "popup_browser_id", req.PopupID,
		"host_epoch", uint64(epoch), "native_browser_key", uint64(browser), "profile_generation", uint64(profile), "profile_kind", int(kind),
		"chromium_embargo_data", embargoOutcome(int(embargo)))
	reader := h.pagePermissionPolicy.Load()
	refusal := ""
	if reader == nil || reader.lifecycle.Admit == nil || reader.lifecycle.IngressRefused == nil || reader.lifecycle.Terminal == nil {
		refusal = "lifecycle_ports_unavailable"
	} else if !reader.lifecycle.Admit(req, Handle(handle)) {
		refusal = "bounded_lifecycle_capacity_or_duplicate"
	}
	if refusal != "" {
		h.log.Warn("cef.page_permission.ingress_refused", "module", moduleBrowser, "receipt", true,
			"request_id", req.RequestID, "host_epoch", uint64(epoch), "cause", refusal,
			"effect", "exact_native_callback_cancel_required", "policy_claimed", false, "allow_shadow_written", false)
		return 0
	}
	// A bounded, acknowledged ingress: this event has no generic handle-state
	// effects. Never block CEF or leave a dropped request invisibly retained.
	select {
	case h.events <- Event{Handle: Handle(handle), Kind: EventPagePermission, PagePermission: req}:
		return 1
	default:
		reader.lifecycle.IngressRefused(req.Profile, req.RequestID)
		h.log.Warn("cef.page_permission.ingress_refused", "module", moduleBrowser, "receipt", true,
			"request_id", req.RequestID, "host_epoch", uint64(epoch), "native_browser_key", uint64(browser),
			"profile_generation", uint64(profile), "cause", "event_queue_full", "effect", "exact_native_callback_cancel_required",
			"policy_claimed", false, "allow_shadow_written", false)
		return 0
	}
}

//export goCefPagePermissionIngressCancelled
func goCefPagePermissionIngressCancelled(epoch, id C.ulonglong, result C.int) {
	log := slog.Default()
	if owner, live := nativeHosts.Load(uint64(epoch)); live {
		log = owner.(*Host).log
	}
	log.Info("cef.page_permission.ingress_cancelled", "module", moduleBrowser, "receipt", true,
		"host_epoch", uint64(epoch), "request_id", uint64(id), "native_result", int(result),
		"callback_consumed", result == 1, "policy_claimed", false, "allow_shadow_written", false,
		"original_resource_delivery", "unconfirmed")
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
		case -2:
			return fmt.Errorf("cef: page permission request %d was refused because its allow-once ownership table is full", requestID)
		case -3:
			return ErrPagePermissionRuleChanged
		case -4:
			return ErrPagePermissionShadowUnavailable
		case -5:
			return &DispatchError{Code: "effect_interrupted", EffectStarted: true, Cause: ErrPagePermissionShadowUnavailable}
		}
		return nil
	})
}

// ErrPagePermissionGone is returned by callers that find the request already
// resolved; kept as a sentinel for errors.Is at the wiring layer.
var ErrPagePermissionGone = errors.New("cef: page permission request is no longer pending")
