//go:build linux

package cef

/*
#include "shim_input_trace_linux.h"
*/
import "C"

import "time"

// linuxInputObserver is the main-thread state of the XInput2 raw-event
// observer (shim_input_trace_linux.c). Main thread only.
type linuxInputObserver struct {
	opened bool
	// minOffset is the smallest (local monotonic ms - X server ms) seen. The
	// X server clock has its own origin, so an event's OS queue time is its
	// offset above the fastest event observed so far: an estimate, labelled
	// as one in the observer receipt.
	minOffset  int64
	haveOffset bool
}

var (
	linuxInput      linuxInputObserver
	linuxInputEpoch = time.Now()
)

// linuxInputTraceTurn runs once per active main-loop turn, just before the
// glib dispatch in which Chromium reads its own copy of the X input: it opens
// a record per raw event that addresses Gormlin and hands every open record
// to that turn.
func linuxInputTraceTurn(h *Host) {
	if !linuxInput.opened {
		linuxInput.opened = true
		if C.shim_input_trace_linux_open() == 1 {
			hostLog(h).Info("cef.input.observer", "module", moduleBrowser, "receipt", true,
				"platform", "linux", "available", true, "source", "xinput2_raw_events",
				"os_queue_basis", "x_server_time_min_offset_estimate")
		} else {
			hostLog(h).Info("cef.input.observer", "module", moduleBrowser, "receipt", true,
				"platform", "linux", "available", false,
				"cause", C.GoString(C.shim_input_trace_linux_cause()),
				"effect", "no per-input receipts or stuck-input warnings on Linux; pump interval lines continue")
		}
	}
	var events [16]C.shim_input_trace_event_t
	n := int(C.shim_input_trace_linux_poll(&events[0], C.int(len(events))))
	now := time.Now()
	for i := 0; i < n; i++ {
		e := events[i]
		inputTrace.dequeued(now, inputKind(e.kind), linuxInput.osQueue(now, uint32(e.server_ms)),
			inputTarget{role: uint8(e.role), handle: int32(e.handle), native: uint64(e.native)})
	}
	inputTrace.handAll(now)
}

func (l *linuxInputObserver) osQueue(now time.Time, serverMS uint32) time.Duration {
	local := uint32(now.Sub(linuxInputEpoch).Milliseconds())
	offset := int64(int32(local - serverMS)) // both clocks wrap at 32 bits
	if !l.haveOffset || offset < l.minOffset {
		l.minOffset, l.haveOffset = offset, true
	}
	return time.Duration(offset-l.minOffset) * time.Millisecond
}
