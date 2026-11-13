//go:build windows

package cef

import (
	"sync/atomic"
	"time"
)

// Windows runs its move/size and menu modal loops inside the DispatchMessage
// call the watchdog is timing. The shell's modal pump services CEF from inside
// those loops, so the stall clock measures time since the owner thread last
// serviced CEF, not time since the call began.

// Loop kinds passed by shim_resize_windows.c.
const (
	nestedLoopNone     = 0
	nestedLoopMoveSize = 1
	nestedLoopMenu     = 2
)

func nestedLoopName(kind int32) string {
	switch kind {
	case nestedLoopMoveSize:
		return "move_size"
	case nestedLoopMenu:
		return "menu"
	}
	return "none"
}

// nativeNested is one native call's nested-loop state. The owner thread
// writes it; the watchdog goroutine reads only the atomics.
type nativeNested struct {
	loop      atomic.Int32  // last loop kind entered inside this call
	open      atomic.Bool   // that loop has not exited yet
	servicing atomic.Int32  // depth of a nested CEF service in progress
	lastEnd   atomic.Int64  // unix ns when the last nested service finished
	services  atomic.Uint64 // completed nested services
	worst     time.Duration // owner thread only: longest gap a service closed
	recovered bool          // owner thread only: recovery receipt logged
}

// ownerNativePump is the running host's pump. One CEF host runs per process.
var ownerNativePump atomic.Pointer[nativePump]

// unserviced is how long the owner thread has gone without servicing CEF in
// this call. It is zero while a nested service runs, because CEF is running.
func (op *nativeOperation) unserviced(now time.Time) time.Duration {
	if op.nested.servicing.Load() > 0 {
		return 0
	}
	mark := op.started
	if end := op.nested.lastEnd.Load(); end != 0 {
		mark = time.Unix(0, end)
	}
	return now.Sub(mark)
}

func activeNative() (*nativePump, *nativeOperation) {
	p := ownerNativePump.Load()
	if p == nil {
		return nil, nil
	}
	return p, p.active.Load()
}

// nativeNestedLoop records a modal loop entering or exiting inside the active
// native call, so a stall names the loop. Owner thread only.
func nativeNestedLoop(kind int, open bool) {
	if _, op := activeNative(); op != nil {
		op.nested.loop.Store(int32(kind))
		op.nested.open.Store(open)
	}
}

// nativeServiceBegin marks a nested CEF service starting inside the active
// native call. The first service after a stall warning logs the recovery.
// Owner thread only; pass the result to nativeServiceEnd.
func nativeServiceBegin() *nativeOperation {
	p, op := activeNative()
	if op == nil {
		return nil
	}
	if op.nested.servicing.Load() == 0 {
		gap := op.unserviced(time.Now())
		op.nested.worst = max(op.nested.worst, gap)
		if op.warned.Load() && !op.nested.recovered {
			op.nested.recovered = true
			p.logRecovered(op, gap, "nested_service")
		}
	}
	op.nested.servicing.Add(1)
	return op
}

// nativeServiceEnd stores the finish time before the depth drops, so the
// watchdog never measures a gap across the service itself.
func nativeServiceEnd(op *nativeOperation) {
	if op == nil {
		return
	}
	if op.nested.servicing.Load() == 1 {
		op.nested.lastEnd.Store(time.Now().UnixNano())
		op.nested.services.Add(1)
	}
	op.nested.servicing.Add(-1)
}

// stallCause names what held the owner thread for a stall line.
func (op *nativeOperation) stallCause() string {
	switch {
	case op.nested.open.Load() && op.nested.services.Load() == 0:
		return "modal_loop_never_serviced_cef"
	case op.nested.open.Load():
		return "modal_loop_stopped_servicing_cef"
	}
	return "native_call_held_owner_thread"
}
