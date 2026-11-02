//go:build darwin

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"log/slog"
	"time"
)

const (
	liveResizeBegin    = 1
	liveResizeProgress = 2
	liveResizeEnd      = 3
)

type liveResizeState struct {
	active       bool
	gestureID    uint64
	started      time.Time
	lastProgress time.Time
}

func (p *pump) observeLiveResize(kind int, gestureID uint64, inLiveResize bool,
	width, height float64, boundsCount, threadID uint64, commandQueueDepth int) {
	now := time.Now()
	if kind == liveResizeBegin {
		p.liveResize = liveResizeState{active: true, gestureID: gestureID,
			started: now, lastProgress: now}
		if loop := activeMainThread.Load(); loop != nil {
			loop.watch.setResizing(true)
		}
		p.log.Info("cef.mac.live_resize.begin", "module", moduleBrowser, "receipt", true,
			"gesture_id", gestureID, "in_live_resize", inLiveResize,
			"width_points", width, "height_points", height,
			"native_bounds_count", boundsCount, "cef_pump_calls", p.pumpCount.Load(),
			"command_queue_depth", commandQueueDepth, "thread_id", threadID)
		return
	}
	state := &p.liveResize
	if !state.active || state.gestureID != gestureID {
		return
	}
	if kind == liveResizeProgress {
		if now.Sub(state.lastProgress) < 500*time.Millisecond ||
			!moduleDebugEnabled(p.log, moduleBrowser) {
			return
		}
		state.lastProgress = now
		p.log.Debug("cef.mac.live_resize.progress", "module", moduleBrowser,
			"gesture_id", gestureID, "in_live_resize", inLiveResize,
			"width_points", width, "height_points", height,
			"elapsed_ms", now.Sub(state.started).Milliseconds(),
			"native_bounds_count", boundsCount, "cef_pump_calls", p.pumpCount.Load(),
			"command_queue_depth", commandQueueDepth, "thread_id", threadID)
		return
	}
	if kind == liveResizeEnd {
		p.log.Info("cef.mac.live_resize.end", "module", moduleBrowser, "receipt", true,
			"gesture_id", gestureID, "in_live_resize", inLiveResize,
			"width_points", width, "height_points", height,
			"elapsed_ms", now.Sub(state.started).Milliseconds(),
			"native_bounds_count", boundsCount, "cef_pump_calls", p.pumpCount.Load(),
			"command_queue_depth", commandQueueDepth, "thread_id", threadID)
		state.active = false
		if loop := activeMainThread.Load(); loop != nil {
			loop.watch.setResizing(false)
		}
	}
}

func moduleDebugEnabled(log *slog.Logger, module string) bool {
	if filter, ok := log.Handler().(interface {
		ModuleEnabled(string, slog.Level) bool
	}); ok {
		return filter.ModuleEnabled(module, slog.LevelDebug)
	}
	return log.Enabled(context.Background(), slog.LevelDebug)
}

//export goCefLiveResizeEvent
func goCefLiveResizeEvent(kind C.int, gestureID C.ulonglong, inLiveResize C.int,
	width, height C.double, boundsCount, threadID C.ulonglong) {
	h := getActiveHost()
	if h == nil || h.pump == nil {
		return
	}
	h.pump.observeLiveResize(int(kind), uint64(gestureID), inLiveResize != 0,
		float64(width), float64(height), uint64(boundsCount), uint64(threadID), len(h.cmdCh))
}
