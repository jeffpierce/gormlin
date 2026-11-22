//go:build darwin

package cef

import "C"

import "time"

// goCefInputDequeued opens the input-route record for one NSEvent that
// shim_mac_pump_events took off the AppKit queue, before [NSApp sendEvent:].
// It returns the correlation id the pump hands back after sendEvent: returns.
// Main thread.
//
//export goCefInputDequeued
func goCefInputDequeued(kind C.int, osQueueUS C.longlong, role, handle C.int, native C.ulonglong) C.ulonglong {
	osQueue := time.Duration(-1)
	if osQueueUS >= 0 {
		osQueue = time.Duration(osQueueUS) * time.Microsecond
	}
	return C.ulonglong(inputTrace.dequeued(time.Now(), inputKind(kind), osQueue,
		inputTarget{role: uint8(role), handle: int32(handle), native: uint64(native)}))
}

// goCefInputHanded records that sendEvent: returned for the event. Main thread.
//
//export goCefInputHanded
func goCefInputHanded(id C.ulonglong) {
	inputTrace.handed(time.Now(), uint64(id))
}
