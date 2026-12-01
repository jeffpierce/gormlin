//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_ext_go.h"
*/
import "C"

import "log/slog"

// NativeNavigationPhase names an engine observation. It is intentionally
// separate from EventLoadEnd and host command receipts: no phase here claims
// that a Gormlin navigation command completed.
type NativeNavigationPhase string

const (
	NativeBeforeBrowse     NativeNavigationPhase = "before_browse"
	NativeResourceStart    NativeNavigationPhase = "resource_start"
	NativeResourceRedirect NativeNavigationPhase = "resource_redirect"
	NativeResourceComplete NativeNavigationPhase = "resource_complete"
	NativeFrameCreated     NativeNavigationPhase = "frame_created"
	NativeDocumentCreated  NativeNavigationPhase = "document_created"
	NativeDocumentCommit   NativeNavigationPhase = "document_commit"
	NativeDocumentError    NativeNavigationPhase = "document_error"
	NativeAddressChange    NativeNavigationPhase = "address_change"
)

const (
	NativeFlagUserGesture = 1 << iota
	NativeFlagRedirect
	NativeFlagMainFrame
	NativeFlagNavigation
)

// NativeFlagExtensionControl is set by Go, not the shim: the observation is
// from Gormlin's hidden chrome://extensions browser, never a page target.
const NativeFlagExtensionControl = 1 << 16

// CEF keeps the source value in the low byte and adds qualifiers above it.
// These are the only transition facts the host uses for history semantics:
// forward/back is an existing engine transition, while reload is retained as
// a fresh observed access. Everything else is a new native navigation.
const (
	NativeTransitionSourceMask  int64 = 0xFF
	NativeTransitionReload      int64 = 8
	NativeTransitionForwardBack int64 = 0x01000000
)

func NativeTransitionIsTraversal(value int64) bool {
	return value&NativeTransitionForwardBack != 0
}

func NativeTransitionIsReload(value int64) bool {
	return value&NativeTransitionSourceMask == NativeTransitionReload
}

// NativeNavigationObservation is bounded, body-free CEF provenance. Request
// and document lifecycle observations are separate records. RequestID is 0
// when CEF did not provide one; Handle can be 0 for IO-thread observations,
// which are routed by BrowserID instead of reading the UI-only slot table.
type NativeNavigationObservation struct {
	Phase      NativeNavigationPhase
	BrowserID  int64
	RequestID  uint64
	Status     int64
	HTTPStatus int64
	Transition int64
	Flags      int64
	FrameID    string
	URL        string
	Truncated  bool
}

func nativePhase(v C.int) NativeNavigationPhase {
	switch int(v) {
	case C.SHIM_NAV_BEFORE_BROWSE:
		return NativeBeforeBrowse
	case C.SHIM_NAV_RESOURCE_START:
		return NativeResourceStart
	case C.SHIM_NAV_RESOURCE_REDIRECT:
		return NativeResourceRedirect
	case C.SHIM_NAV_RESOURCE_COMPLETE:
		return NativeResourceComplete
	case C.SHIM_NAV_FRAME_CREATED:
		return NativeFrameCreated
	case C.SHIM_NAV_DOCUMENT_CREATED:
		return NativeDocumentCreated
	case C.SHIM_NAV_DOCUMENT_COMMIT:
		return NativeDocumentCommit
	case C.SHIM_NAV_DOCUMENT_ERROR:
		return NativeDocumentError
	case C.SHIM_NAV_ADDRESS_CHANGE:
		return NativeAddressChange
	default:
		return NativeNavigationPhase(rawCode("native_phase", int(v)))
	}
}

// goCefNavigation is called directly from CEF callbacks. Its C ABI is kept
// scalar and bounded: C copies at most 512 UTF-16 units for each string before
// this callback, then Go copies them again before returning to CEF. It must
// remain nonblocking because resource callbacks run on CEF IO threads.
//
//export goCefNavigation
func goCefNavigation(handle C.int, phase C.int, browserID C.int,
	requestID C.ulonglong, status C.int, httpStatus C.int, transition C.int,
	flags C.int, frameID *C.ushort, frameLen C.int, url *C.ushort,
	urlLen C.int, truncated C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.native_navigation.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser,
			"phase", nativePhase(phase), "browser_id", int(browserID))
		return
	}
	obs := &NativeNavigationObservation{
		Phase:      nativePhase(phase),
		BrowserID:  int64(browserID),
		RequestID:  uint64(requestID),
		Status:     int64(status),
		HTTPStatus: int64(httpStatus),
		Transition: int64(transition),
		Flags:      int64(flags),
		FrameID:    decodeUTF16(frameID, frameLen),
		URL:        decodeUTF16(url, urlLen),
		Truncated:  truncated != 0,
	}
	// Handle-bearing observations come only from UI-thread callbacks, where the
	// shim's control binding is safe to read.
	if handle != 0 && C.shim_ext_is_control(handle) != 0 {
		obs.Flags |= NativeFlagExtensionControl
	}
	slog.Info("cef.native_navigation", "module", moduleBrowser,
		"phase", obs.Phase, "browser_id", obs.BrowserID, "request_id", obs.RequestID,
		"status", obs.Status, "http_status", obs.HTTPStatus,
		"transition", obs.Transition, "flags", obs.Flags, "truncated", obs.Truncated)
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventNativeNavigation, Native: obs})
}

//export goCefArtifactNavigationBlocked
func goCefArtifactNavigationBlocked(handle C.int, browserID C.int,
	frameID *C.ushort, frameLen C.int) {
	slog.Debug("artifact iframe navigation blocked", "module", moduleBrowser,
		"receipt", true, "browser_id", int64(browserID),
		"frame_id", decodeUTF16(frameID, frameLen), "decision", "refused",
		"cause", "artifact_frame_navigation")
}
