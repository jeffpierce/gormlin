//go:build windows

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"fmt"
	"log/slog"
	"time"
	"unsafe"
)

type captionRegion struct {
	X, Y, Width, Height int
	Draggable           bool
}

// All access is on the existing CEF/native owner thread. Samples describe
// Chromium's received vector, not proof that Windows accepted a drag region.
type captionObservationState struct {
	regionRevision, fingerprint uint64
	regionCount, draggable      int
	viewBounds                  Rect
	regions                     []captionRegion
	regionLogged                time.Time
	sequence, lastInput         uint64
	hitObserved                 bool
	lastHit                     int64
	nativeWindowStarted         time.Time
	nativeWindowCount, skipped  int
}

//export goCefCaptionRegionsRejected
func goCefCaptionRegionsRejected(handle, browserID C.int, count C.ulonglong) {
	if h := getActiveHost(); h != nil {
		h.log.Warn("cef.caption.regions.rejected", "effect", "caption_regions_not_forwarded", "module", moduleBrowser, "receipt", true,
			"thread_id", h.threadID, "handle", int(handle), "browser_id", int(browserID),
			"region_count", uint64(count), "reason", "existing_region_count_bound_exceeded", "forwarded_to_cef", false)
	}
}

//export goCefCaptionRegions
func goCefCaptionRegions(handle, browserID, count, draggable, excluded C.int,
	fingerprint C.ulonglong, sample *C.int, sampleCount, x, y, width, height, sameWindow C.int) {
	h := getActiveHost()
	if h == nil || sampleCount < 0 || sampleCount > 8 || count < 0 || count > 256 ||
		(sampleCount != 0 && sample == nil) {
		return
	}
	state := &h.caption
	bounds := Rect{X: int32(x), Y: int32(y), W: int32(width), H: int32(height)}
	changed := state.regionRevision == 0 || state.fingerprint != uint64(fingerprint) || state.viewBounds != bounds
	if !changed && sameWindow != 0 {
		return
	}
	semanticChange := state.regionRevision == 0 || state.regionCount != int(count) || state.draggable != int(draggable)
	state.regionRevision++
	state.fingerprint, state.regionCount, state.draggable = uint64(fingerprint), int(count), int(draggable)
	state.viewBounds = bounds
	values := unsafe.Slice(sample, int(sampleCount)*5)
	state.regions = make([]captionRegion, int(sampleCount))
	for i := range state.regions {
		base := i * 5
		state.regions[i] = captionRegion{X: int(values[base]), Y: int(values[base+1]),
			Width: int(values[base+2]), Height: int(values[base+3]), Draggable: values[base+4] != 0}
	}
	// Continuous edge resize can send many geometry revisions. Keep required
	// summary receipts at most twice per second unless region semantics change.
	level := slog.LevelDebug
	if semanticChange || sameWindow == 0 || time.Since(state.regionLogged) >= 500*time.Millisecond {
		level = slog.LevelInfo
		state.regionLogged = time.Now()
	}
	if h.log.Enabled(context.Background(), level) {
		h.log.Log(context.Background(), level, "cef.caption.regions", "module", moduleBrowser,
			"receipt", true, "thread_id", h.threadID, "handle", int(handle), "browser_id", int(browserID),
			"revision", state.regionRevision, "region_count", int(count), "draggable_count", int(draggable),
			"excluded_count", int(excluded), "sample", state.regions, "sample_omitted", int(count)-int(sampleCount),
			"fingerprint", fmt.Sprintf("%016x", state.fingerprint), "shell_view_bounds", bounds,
			"same_window_after_call", sameWindow != 0, "installation_observation", "CEF_void_call_returned; native_hit_test_separate")
	}
}

func captionHitName(value int64) string {
	return map[int64]string{-1: "transparent", 0: "nowhere", 1: "client", 2: "caption",
		3: "system_menu", 8: "minimize", 9: "maximize", 10: "left", 11: "right", 12: "top",
		13: "top_left", 14: "top_right", 15: "bottom", 16: "bottom_left", 17: "bottom_right", 20: "close"}[value]
}

//export goCefCaptionNative
func goCefCaptionNative(message C.uint, detail C.longlong, x, y, leftDown C.int,
	capture, target C.ulonglong) {
	h := getActiveHost()
	if h == nil {
		return
	}
	state := &h.caption
	state.sequence++
	kind, coordinate := "", false
	level := slog.LevelInfo
	switch uint32(message) {
	case 0x84: // The unchanged DefSubclassProc return value, not a new probe.
		kind, coordinate = "hit_test", true
		if state.hitObserved && state.lastHit == int64(detail) {
			level = slog.LevelDebug
		}
		state.hitObserved, state.lastHit = true, int64(detail)
	case 0xa1, 0xa2:
		kind, coordinate = "nonclient_left_down", true
		if message == 0xa2 {
			kind = "nonclient_left_up"
		} else {
			state.lastInput = state.sequence
		}
	case 0x201:
		kind, coordinate = "shell_client_left_down", true
		state.lastInput = state.sequence
	case 0x112:
		kind = "system_move"
		if int64(detail)&0xfff0 == 0xf000 {
			kind = "system_size"
		}
	case 0x231:
		kind = "move_size_loop_entered"
	case 0x232:
		kind = "move_size_loop_exited"
	case 0x215:
		kind = "capture_changed"
	case 0x82:
		kind = "window_destroyed"
	default:
		return
	}
	// Native hit-test changes and mouse clicks can be noisy. Default receipts
	// retain eight per second plus every move-loop/command boundary; remaining
	// input observations use the existing browser Debug selection.
	if time.Since(state.nativeWindowStarted) >= time.Second {
		state.nativeWindowStarted, state.nativeWindowCount = time.Now(), 0
	}
	if coordinate && level == slog.LevelInfo {
		state.nativeWindowCount++
		if state.nativeWindowCount > 8 {
			level = slog.LevelDebug
		}
	}
	if !h.log.Enabled(context.Background(), level) {
		state.skipped++
		return
	}
	hit := ""
	if message == 0x84 || message == 0xa1 || message == 0xa2 {
		hit = captionHitName(int64(detail))
	}
	h.log.Log(context.Background(), level, "cef.caption.native", "module", moduleBrowser, "receipt", true,
		"thread_id", h.threadID, "sequence", state.sequence, "last_input_sequence", state.lastInput,
		"event", kind, "message", fmt.Sprintf("0x%X", uint32(message)), "native_detail", int64(detail),
		"hit_test", hit, "has_screen_point", coordinate, "screen_x", int(x), "screen_y", int(y),
		"point_unit", "Win32_message_screen_coordinates",
		"left_button_down_at_dispatch", leftDown != 0, "capture_hwnd", uint64(capture), "target_hwnd", uint64(target),
		"region_revision", state.regionRevision, "region_count", state.regionCount,
		"region_sample", state.regions, "shell_view_bounds", state.viewBounds, "suppressed_since_receipt", state.skipped)
	state.skipped = 0
}
