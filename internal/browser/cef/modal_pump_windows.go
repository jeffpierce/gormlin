//go:build windows

package cef

/*
#include "shim.h"
int shim_resize_read_bounds(unsigned long long window, int* bounds);
*/
import "C"

import (
	"context"
	"log/slog"
	"time"
)

type modalPumpState struct {
	active                   bool
	ticks, commands, bounds  uint64
	pumpStart                uint64
	activeSkips, futureSkips uint64
	started, lastObservation time.Time
	operation                uint64
	window, timer            uint64
	osmodal                  bool
	loop                     int
	cefBounds                [4]int
}

// The Windows move/size and menu modal loops dispatch this callback on the
// same locked thread as Host.run. Service its existing command queue and CEF
// so the shell keeps rendering and stage.rect reaches the content view during
// the loop. Do not recursively drain native messages: Windows owns that loop.
//
//export goCefModalPump
func goCefModalPump(phase C.int, nativeError C.uint, window, timer C.ulonglong, osmodal, loop C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	if phase != 0 {
		state := &h.pump.modal
		name := "entered"
		if phase == 1 {
			operation := state.operation + 1
			now := time.Now()
			*state = modalPumpState{active: true, pumpStart: h.pump.completedWork,
				started: now, lastObservation: now, operation: operation,
				window: uint64(window), timer: uint64(timer), osmodal: osmodal != 0, loop: int(loop)}
		}
		if phase == 2 {
			name = "exited"
			state.active = false
		}
		nativeNestedLoop(state.loop, state.active)
		h.logModalProgress(name, uint32(nativeError), false)
		return
	}
	h.pump.modal.ticks++
	defer h.observeModalProgress()
	// A tick nested inside CEF's own work cannot run CEF; it is not a service.
	if !h.pump.active {
		defer nativeServiceEnd(nativeServiceBegin())
	}
	deadline := time.Now().Add(nativeBatchBudget)
	for count := 0; count < nativeBatchLimit && time.Now().Before(deadline); count++ {
		if req := h.takeBrowserStop(); req != nil {
			h.pump.modal.commands++
			h.executeRequest(req)
			continue
		}
		select {
		case req := <-h.cmdCh:
			h.pump.modal.commands++
			h.executeRequest(req)
		case <-h.stopCh:
			return
		default:
			h.pump.fire()
			return
		}
	}
	h.pump.fire()
}

//export goCefModalBounds
func goCefModalBounds(x, y, width, height C.int) {
	h := getActiveHost()
	if h == nil || !h.pump.modal.active {
		return
	}
	state := &h.pump.modal
	state.bounds++
	state.cefBounds = [4]int{int(x), int(y), int(width), int(height)}
	if state.bounds <= 4 && modalDebugEnabled(h.log) {
		h.log.Debug("cef.resize.bounds", "module", moduleBrowser, "thread_id", h.threadID,
			"resize_id", state.operation, "window", state.window, "during_modal", true,
			"sequence", state.bounds, "x", int(x), "y", int(y), "width", int(width), "height", int(height))
	}
	h.observeModalProgress()
}

// Bounds callbacks also drive observation: a starved timer must not hide
// continuing native size changes. No extra work or input is dispatched here.
func (h *Host) observeModalProgress() {
	state := &h.pump.modal
	if time.Since(state.lastObservation) < 500*time.Millisecond || !modalDebugEnabled(h.log) {
		return
	}
	state.lastObservation = time.Now()
	h.logModalProgress("progress", 0, true)
}

func modalDebugEnabled(log *slog.Logger) bool {
	if filter, ok := log.Handler().(interface{ ModuleEnabled(string, slog.Level) bool }); ok {
		return filter.ModuleEnabled(moduleBrowser, slog.LevelDebug)
	}
	return log.Enabled(context.Background(), slog.LevelDebug)
}

func (h *Host) logModalProgress(phase string, nativeError uint32, debug bool) {
	state := &h.pump.modal
	var rect [4]C.int
	valid := C.shim_resize_read_bounds(C.ulonglong(state.window), &rect[0]) != 0
	args := []any{"module", moduleBrowser, "receipt", true, "thread_id", h.threadID,
		"resize_id", state.operation, "loop", nestedLoopName(int32(state.loop)),
		"window", state.window, "timer_id", state.timer, "phase", phase,
		"during_modal", state.active, "elapsed_ms", time.Since(state.started).Milliseconds(),
		"timer_error", nativeError, "osmodal_export_resolved", state.osmodal,
		"timer_ticks", state.ticks, "host_commands", state.commands, "command_depth", len(h.cmdCh),
		"bounds_callbacks", state.bounds, "cef_pump_calls", h.pump.completedWork - state.pumpStart,
		"pump_active", h.pump.active, "active_guard_skips", state.activeSkips,
		"future_due_skips", state.futureSkips, "pump_due_unix_ns", h.pump.dueAt.Load(),
		"native_bounds_valid", valid, "x", int(rect[0]), "y", int(rect[1]),
		"width", int(rect[2]), "height", int(rect[3]),
		"cef_bounds_observed", state.bounds != 0, "cef_x", state.cefBounds[0],
		"cef_y", state.cefBounds[1], "cef_width", state.cefBounds[2], "cef_height", state.cefBounds[3]}
	if debug {
		h.log.Debug("cef.resize.modal", args...)
	} else {
		h.log.Info("cef.resize.modal", args...)
	}
}
