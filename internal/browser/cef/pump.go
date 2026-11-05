//go:build windows

package cef

/*
#include "shim.h"
#include "shim_content_close_windows.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"
)

// pump implements the D1/spike-derived external message pump: CEF's
// on_schedule_message_pump_work callback (exported here as
// goCefSchedulePump) tells the host thread when it next wants
// shim_do_work called; a fallback cadence keeps calling shim_do_work even
// if the callback goes silent (spike main.go's pattern, made production
// grade per the cef-host brief).
//
// OWNERSHIP: dueAt is the only mutable field and it is an atomic.Int64
// (unix nanoseconds since epoch; 0 means "no pending schedule"), because
// goCefSchedulePump can be invoked by CEF on any of its own internal
// threads (browser process IO thread, etc. -- the shim gives no thread
// guarantee for this callback), while runLoop below only ever runs on the
// Host's single locked OS thread. No mutex is needed because there is
// exactly one word of state and atomic.Int64 gives it a total order; wake
// is a best-effort, non-blocking nudge (buffered 1) so a schedule call
// that arrives while runLoop is between select iterations is not lost
// silently -- if the channel is already full, runLoop is already going to
// wake up and re-read dueAt before its next sleep anyway.
type pump struct {
	dueAt    atomic.Int64
	threadID atomic.Uint32
	wake     chan struct{}
	log      *slog.Logger

	// pumpCount is incremented every shim_do_work call, read by host.go's
	// 5s cadence-stats ticker and reset there. Atomic for the same
	// cross-thread reason as dueAt (the stats ticker runs on its own
	// goroutine, not the host thread).
	pumpCount     atomic.Int64
	completedWork uint64 // owner-thread monotonic total; cadence stats never reset it
	active        bool   // owner thread only; nested native callbacks must not reenter CEF
	modal         modalPumpState
	starve        starvationTracker // owner thread only
}

// fallbackCadence is the pump interval used when no schedule callback has
// arrived recently (CEF official external-pump pattern caps waits at 33 ms;
// callback is silent).
const fallbackCadence = 33 * time.Millisecond

// starvationThreshold is the maximum acceptable lag between a scheduled due
// time and the actual shim_do_work call before it is logged as starvation
// (cef-host brief: "log pump starvation > 250 ms between due and actual").
const starvationThreshold = 250 * time.Millisecond

func newPump(log *slog.Logger) *pump {
	return &pump{
		wake: make(chan struct{}, 1),
		log:  log,
	}
}

// schedule records a requested due time and nudges runLoop. Called from
// goCefSchedulePump, which may run on an arbitrary CEF thread.
func (p *pump) schedule(delayMS int64) {
	// CEF uses INT_MAX for its idle fallback. If a real deadline is already
	// pending, keep it; otherwise arm the official 33 ms maximum wait. Other
	// requests replace the deadline and are capped to one 30 Hz interval.
	const idleDelayMS int64 = 1<<31 - 1
	if delayMS == idleDelayMS {
		if p.dueAt.Load() != 0 {
			return
		}
		delayMS = int64(fallbackCadence / time.Millisecond)
	} else if delayMS < 0 {
		delayMS = 0
	}
	if delayMS > int64(fallbackCadence/time.Millisecond) {
		delayMS = int64(fallbackCadence / time.Millisecond)
	}
	due := time.Now().Add(time.Duration(delayMS) * time.Millisecond).UnixNano()
	p.dueAt.Store(due)
	nativeWakeThread(p.threadID.Load())
	select {
	case p.wake <- struct{}{}:
	default:
		// The owner is already awake and will reread the replaced deadline.
	}
}

// fire is called by host.go's run() loop after its select wakes for a pump
// reason (the wake channel or the sleep timer expiring). It must be called
// only from the Host's locked OS thread, because shim_do_work is a shim
// call. It only actually invokes shim_do_work if the recorded due time has
// arrived (or there is no pending due time at all, meaning the fallback
// cadence itself is the reason for this wake); an early wake from a
// schedule() call for a still-future due time is a no-op here, and the next
// loop iteration's nextWait() computes the correct remaining sleep.
func (p *pump) fire() {
	if p.active {
		if p.modal.active {
			p.modal.activeSkips++
		}
		return // The modal timer retries on its next owner-thread tick.
	}
	due := p.dueAt.Load()
	now := time.Now()
	if due != 0 && now.UnixNano() < due {
		if p.modal.active {
			p.modal.futureSkips++
		}
		return
	}
	late := false
	if due != 0 {
		lag := now.Sub(time.Unix(0, due))
		if lag > starvationThreshold {
			late = true
			p.starve.lag(p.log, lag, false, []any{"module", moduleBrowser, "lag_ms", lag.Milliseconds()})
		}
		p.dueAt.Store(0)
	}
	if !late {
		p.starve.ok(p.log)
	}
	p.active = true
	C.shim_do_work()
	p.active = false
	p.completedWork++
	p.pumpCount.Add(1)
}

// nextWait returns how long to sleep before the pump loop should next check
// in: the time remaining until a pending due time, clamped to the fallback
// cadence so a silent callback is never starved for longer than that.
func (p *pump) nextWait() time.Duration {
	due := p.dueAt.Load()
	if due == 0 {
		return fallbackCadence
	}
	remaining := time.Until(time.Unix(0, due))
	if remaining <= 0 {
		return 0
	}
	if remaining > fallbackCadence {
		return fallbackCadence
	}
	return remaining
}

// takePumpCount reads and resets the pump-call counter, used by host.go's
// 5s cadence-stats log line.
func (p *pump) takePumpCount() int64 {
	return p.pumpCount.Swap(0)
}

//export goCefSchedulePump
func goCefSchedulePump(delayMS C.longlong) {
	h := getActiveHost()
	if h == nil {
		return
	}
	h.pump.schedule(int64(delayMS))
}

// WindowHandle returns handle's native child HWND (shim_get_hwnd, added at
// join), for PrintWindow capture and the parent-check receipt. 0 for a
// closed/invalid handle.
func (h *Host) WindowHandle(handle Handle) (uintptr, error) {
	var out uintptr
	err := h.Do(func() error {
		out = uintptr(C.shim_get_hwnd(C.int(handle)))
		return nil
	})
	return out, err
}

// SetBounds repositions handle's native child window.
func (h *Host) SetBounds(handle Handle, r Rect) error {
	return h.Do(func() error {
		var win32Error C.uint
		if C.shim_set_bounds(C.int(handle), C.int(r.X), C.int(r.Y), C.int(r.W), C.int(r.H), &win32Error) == 0 {
			return fmt.Errorf("cef: native bounds apply failed: handle=%d win32_error=%d", handle, uint32(win32Error))
		}
		return nil
	})
}

// Show shows or hides handle's native child window (D2: hidden whenever the
// Stage tab is not Browser).
func (h *Host) Show(handle Handle, show bool) error {
	return h.Do(func() error {
		v := 0
		if show {
			v = 1
		}
		C.shim_show(C.int(handle), C.int(v))
		return nil
	})
}

// Close requests handle be closed and waits for its BeforeClose event, or
// for ctx to end first.
func (h *Host) Close(ctx context.Context, handle Handle) error {
	wait := make(chan struct{})
	if !h.registerCloseWaiter(handle, wait) {
		return nil
	}

	if err := h.Do(func() error {
		var win32 C.uint
		if C.shim_close_checked(C.int(handle), &win32) < 0 {
			return fmt.Errorf("cef: close refused for handle=%d: page window could not be moved off the shell window first (win32=%d)", handle, uint32(win32))
		}
		return nil
	}); err != nil {
		h.removeCloseWaiter(handle, wait)
		return err
	}

	select {
	case <-wait:
		return nil
	case <-ctx.Done():
		h.removeCloseWaiter(handle, wait)
		return ctx.Err()
	}
}

// Shutdown closes every live browser, waits for their BeforeClose events
// (or ctx), runs shim_shutdown on the host thread, stops run(), and then
// performs a bounded diagnostic observation of same-binary child processes.
// The observation does not guarantee that a crashed host left no orphan.
func (h *Host) Shutdown(ctx context.Context) error {
	h.mu.Lock()
	live := make([]Handle, 0, len(h.handles))
	for hd := range h.handles {
		live = append(live, hd)
	}
	h.mu.Unlock()

	for _, hd := range live {
		if err := h.Close(ctx, hd); err != nil {
			h.log.Warn("cef.shutdown.close_failed", "effect", "page_not_closed_before_shutdown", "module", moduleBrowser, "handle", hd, "error", err)
		}
	}

	if err := h.Do(func() error {
		h.pump.starve.beginTeardown("native_shutdown")
		C.shim_shutdown()
		return nil
	}); err != nil && !errors.Is(err, ErrHostClosed) {
		h.log.Error("cef.shutdown.shim_shutdown_failed", "module", moduleBrowser, "error", err, "effect", "native_cef_shutdown_incomplete")
	}

	h.stopOnce.Do(func() { close(h.stopCh) })
	select {
	case <-h.doneCh:
	case <-ctx.Done():
		return ctx.Err()
	}
	clearActiveHost(h)
	retireHostShellBinding(h)

	count, err := waitForCEFChildProcesses(ctx, uint32(os.Getpid()))
	if err != nil {
		h.log.Warn("cef.shutdown.process_check_failed", "module", moduleBrowser, "receipt", true, "orphan_children", "failed", "observed_children", count, "error", err)
	} else if count != 0 {
		h.log.Warn("cef.shutdown.process_check", "module", moduleBrowser, "receipt", true, "orphan_children", count,
			"cause", "cef_helper_still_alive_after_shutdown", "effect", "helper_process_may_linger")
	} else {
		h.log.Info("cef.shutdown.process_check", "module", moduleBrowser, "receipt", true, "orphan_children", count)
	}
	return nil
}

// Child-process observation helpers live in proccheck_windows.go (split by the
// w5b join to keep this file within the 300-line house limit).
