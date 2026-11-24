//go:build darwin

package cef

/*
int shim_mac_tracking_pump_install(void);
*/
import "C"

import (
	"log/slog"
	"time"
)

// trackingCommandBudget bounds the host commands one tracking-timer fire runs,
// so a burst of queued work cannot hold AppKit's tracking loop (and the
// operator's drag) longer than the fallback cadence it replaces.
const trackingCommandBudget = 8

// trackingLoop counts what the main thread did for Gormlin while one
// [NSApp sendEvent:] ran an AppKit tracking loop (live resize, title-bar
// drag, menu bar). Main thread only.
type trackingLoop struct {
	active    bool
	started   time.Time
	fires     int
	cefWork   int
	commands  int
	resizing  bool
	maxQueued int
}

func installTrackingPump() {
	if C.shim_mac_tracking_pump_install() == 0 {
		slog.Warn("cef.mac.tracking_loop.service_unavailable", "module", moduleBrowser, "receipt", true,
			"cause", "tracking_timer_not_scheduled",
			"effect", "pages_and_shell_stop_repainting_during_window_resize_and_menu_tracking")
	}
}

// goCefMacTrackingPump runs from a common-modes run-loop timer while
// shim_mac_pump_events is inside sendEvent:, on the locked main thread.
//
//export goCefMacTrackingPump
func goCefMacTrackingPump() {
	if loop := activeMainThread.Load(); loop != nil {
		loop.serviceTracking()
	}
}

// serviceTracking is one main-loop turn inside the tracking loop: CEF work
// when due, then queued host commands (stage rects, page geometry), each
// attributed as its own stage by the main-thread watch.
func (loop *mainThreadLoop) serviceTracking() {
	h := loop.host
	if h == nil || loop.engineState != cefEngineActive {
		return
	}
	t := &loop.tracking
	if !t.active {
		*t = trackingLoop{active: true, started: time.Now()}
	}
	t.fires++
	if loop.watch != nil && loop.watch.resizing.Load() {
		t.resizing = true
	}
	if depth := len(h.cmdCh); depth > t.maxQueued {
		t.maxQueued = depth
	}
	outer := loop.watch.suspend()
	defer loop.watch.resume(outer)
	loop.watch.begin(mainStageCEFWork, nil)
	if h.pump.fire() {
		t.cefWork++
	}
	loop.watch.end()
	for i := 0; i < trackingCommandBudget; i++ {
		req := h.takeBrowserStop()
		if req == nil {
			select {
			case req = <-h.cmdCh:
			default:
				return
			}
		}
		loop.executeNativeDispatch(req)
		t.commands++
	}
}

func (loop *mainThreadLoop) executeNativeDispatch(req *doRequest) {
	loop.watch.begin(mainStageCommand, req)
	loop.host.executeRequest(req)
	loop.watch.end()
}

// endTracking closes the accounting after sendEvent: returns: one receipt per
// tracking loop that needed service.
func (loop *mainThreadLoop) endTracking() {
	t := &loop.tracking
	if !t.active {
		return
	}
	log := slog.Default()
	if loop.host != nil && loop.host.log != nil {
		log = loop.host.log
	}
	log.Info("cef.mac.tracking_loop.serviced", "module", moduleBrowser, "receipt", true,
		"elapsed_ms", time.Since(t.started).Milliseconds(), "timer_fires", t.fires,
		"cef_work_calls", t.cefWork, "host_commands", t.commands,
		"max_command_queue_depth", t.maxQueued, "live_resize", t.resizing)
	*t = trackingLoop{}
}
