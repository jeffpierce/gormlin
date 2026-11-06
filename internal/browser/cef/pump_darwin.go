//go:build darwin

package cef

/*
#include "shim.h"
#include "shim_presentation_api.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	dueAt      atomic.Int64
	wake       chan struct{}
	log        *slog.Logger
	liveResize liveResizeState

	// pumpCount is incremented every shim_do_work call, read by host.go's
	// 5s cadence-stats ticker and reset there. Atomic for the same
	// cross-thread reason as dueAt (the stats ticker runs on its own
	// goroutine, not the host thread).
	pumpCount atomic.Int64

	// lastWork is when shim_do_work last returned (unix nanoseconds).
	lastWork atomic.Int64

	starve starvationTracker // owner thread only
}

// fallbackCadence is the pump interval used when no schedule callback has
// arrived recently (cef-host brief: "4 ms fallback cadence when the
// callback is silent").
const fallbackCadence = 4 * time.Millisecond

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
	if delayMS < 0 {
		delayMS = 0
	}
	due := time.Now().Add(time.Duration(delayMS) * time.Millisecond).UnixNano()
	p.dueAt.Store(due)
	select {
	case p.wake <- struct{}{}:
	default:
		// runLoop is already going to wake and re-read dueAt; nothing lost.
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
// It reports whether shim_do_work ran.
func (p *pump) fire() bool {
	due := p.dueAt.Load()
	now := time.Now()
	if due != 0 && now.UnixNano() < due {
		return false
	}
	// fire runs only on the main thread, the same thread that owns the
	// stage watch, so reading its interval here needs no lock.
	var watch *mainThreadWatch
	if loop := activeMainThread.Load(); loop != nil {
		watch = loop.watch
	}
	late := false
	if due != 0 {
		lag := now.Sub(time.Unix(0, due))
		if lag > starvationThreshold {
			// lag_ms counts from CEF's due time and can understate the
			// freeze; since_last_work_ms counts from the previous return.
			attrs := []any{"module", moduleBrowser, "lag_ms", lag.Milliseconds()}
			since := time.Unix(0, due) // the stalled interval starts at the earlier of due and last work
			if last := p.lastWork.Load(); last != 0 {
				attrs = append(attrs, "since_last_work_ms", now.Sub(time.Unix(0, last)).Milliseconds())
				if last < due {
					since = time.Unix(0, last)
				}
			}
			// Starvation under AppKit menu tracking or overlapping a live resize is
			// normal macOS behavior (INFO); anything else froze the pump (WARN).
			expected := watch.expectedStall(since)
			attrs = append(attrs, watch.takeLongest()...)
			late = true
			p.starve.lag(p.log, lag, expected, attrs)
		}
		p.dueAt.Store(0)
	}
	if !late {
		p.starve.ok(p.log)
	}
	watch.resetInterval()
	C.shim_do_work()
	p.lastWork.Store(time.Now().UnixNano())
	p.pumpCount.Add(1)
	return true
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
		if C.shim_mac_content_is_handle(C.int(handle)) != 0 {
			if C.shim_mac_content_show(C.int(handle), C.int(v)) == 0 {
				return errors.New("cef: native content visibility unavailable")
			}
		} else if C.shim_views_show(C.int(handle), C.int(v)) == 0 {
			return errors.New("cef: shell view visibility unavailable")
		}
		return nil
	})
}

// Close requests handle be closed and waits for its BeforeClose event, or
// for ctx to end first.
func (h *Host) Close(ctx context.Context, handle Handle) error {
	if ctx == nil {
		ctx = context.Background()
	}
	wait := make(chan struct{})
	if !h.registerCloseWaiter(handle, wait) {
		return nil
	}

	started := time.Now()
	h.log.Info("cef.close.requested", "module", moduleBrowser, "receipt", true, "handle", handle)
	if err := h.DoContext(ctx, func() error {
		C.shim_close(C.int(handle))
		return nil
	}); err != nil {
		h.removeCloseWaiter(handle, wait)
		return err
	}

	select {
	case <-wait:
		h.log.Info("cef.close.acknowledged", "module", moduleBrowser, "receipt", true,
			"handle", handle, "elapsed_ms", time.Since(started).Milliseconds())
		return nil
	case <-ctx.Done():
		h.removeCloseWaiter(handle, wait)
		h.log.Warn("cef.close.wait_failed", "module", moduleBrowser, "receipt", true,
			"handle", handle, "elapsed_ms", time.Since(started).Milliseconds(), "cause", ctx.Err())
		return ctx.Err()
	}
}
