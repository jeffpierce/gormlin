//go:build linux

package cef

/*
#cgo pkg-config: glib-2.0
#include "shim.h"
int shim_glib_dispatch(int max_iterations);
*/
import "C"

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"time"
)

// CEF Views runs on the locked process-main thread. RunMainThread must be
// invoked by main after Bootstrap and before ordinary Gormlin startup. It
// runs application startup on another goroutine while CEF initialization,
// browser commands, native callbacks and its external pump stay here.
type mainThreadLoop struct {
	tasks       chan func()
	host        *Host // only accessed on the locked main thread
	engineState cefEngineState
}

type cefEngineState uint8

const (
	cefEngineNotStarted cefEngineState = iota
	cefEngineActive
	cefEngineRetired
)

func (loop *mainThreadLoop) validateEngine(h *Host) error {
	if loop == nil || loop.host != h || loop.engineState != cefEngineActive {
		return errors.New("cef: main-thread engine is not active for this host")
	}
	return nil
}

func (loop *mainThreadLoop) markEngineRetired() {
	loop.engineState = cefEngineRetired
}

var activeMainThread atomic.Pointer[mainThreadLoop]

var ErrMainThreadLoopMissing = errors.New("cef: Linux main-thread loop is not running")

func RunMainThread(run func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if run == nil {
		return errors.New("cef: nil application entry")
	}
	loop := &mainThreadLoop{tasks: make(chan func(), 64)}
	if !activeMainThread.CompareAndSwap(nil, loop) {
		return errors.New("cef: Linux main-thread loop already running")
	}
	defer activeMainThread.CompareAndSwap(loop, nil)
	appDone := make(chan error, 1)
	go func() { appDone <- run() }()
	shutdownDone := make(chan error, 1)
	shutdownRunning := false
	var shutdownFailure error
	var shutdownAttemptAtStart uint64
	var handledCloseAttempt uint64
	startShutdown := func(h *Host) {
		if h == nil || shutdownRunning {
			return
		}
		shutdownRunning = true
		shutdownAttemptAtStart = h.closeAttemptSeq.Load()
		go func() {
			shutdownDone <- h.Shutdown(context.Background())
		}()
	}
	ticker := time.NewTicker(4 * time.Millisecond)
	defer ticker.Stop()
	var appErr error
	appFinished := false
	var glibDispatchCount uint64
	glibSummaryAt := time.Now().Add(5 * time.Second)
	for {
		var commands, browserStops <-chan *doRequest
		var restores <-chan Handle
		var wakes <-chan struct{}
		var stopping <-chan struct{}
		var closeAttempt <-chan struct{}
		if h := loop.host; h != nil {
			stopping = h.stopCh
			if loop.engineState == cefEngineActive {
				commands, browserStops = h.cmdCh, h.browserStopCh
				restores = h.axReads.restores
				wakes = h.pump.wake
				closeAttempt = h.closeAttemptWake
			}
		}
		select {
		case task := <-loop.tasks:
			task()
		case req := <-browserStops:
			loop.host.executeRequest(req)
		case req := <-commands:
			loop.host.executeBeforeOrdinary(req)
		case handle := <-restores:
			loop.host.restorePlatformAccessibility(handle)
		case <-wakes:
			if loop.host != nil && loop.engineState == cefEngineActive {
				loop.host.pump.fire()
			}
		case <-ticker.C:
			if loop.host != nil && loop.engineState == cefEngineActive {
				loop.host.pump.fire()
			}
		case <-stopping:
			h := loop.host
			h.closeDispatch()
			loop.host = nil
		case err := <-shutdownDone:
			shutdownRunning = false
			if err != nil {
				shutdownFailure = errors.Join(shutdownFailure, err)
				if h := loop.host; h != nil {
					h.log.Error("cef.shutdown.failed", "module", moduleBrowser,
						"error", err, "host_retained_for_recovery", true)
					if h.closeAttemptSeq.Load() > shutdownAttemptAtStart {
						startShutdown(h)
					}
				}
			}
		case <-closeAttempt:
			if h := loop.host; h != nil {
				if sequence := h.closeAttemptSeq.Load(); sequence > handledCloseAttempt {
					handledCloseAttempt = sequence
					if appFinished && shutdownFailure != nil && !shutdownRunning {
						startShutdown(h)
					}
				}
			}
		case err := <-appDone:
			appErr = err
			appFinished = true
			appDone = nil
			startShutdown(loop.host)
		}
		if loop.host != nil && loop.engineState == cefEngineActive {
			linuxInputTraceTurn(loop.host) // input-route receipts (input_trace_linux.go)
			glibDispatchCount += uint64(C.shim_glib_dispatch(16))
			now := time.Now()
			if !now.Before(glibSummaryAt) {
				if nativeInputDebugEnabled(loop.host.log) {
					loop.host.log.Debug("cef.glib.dispatch", "module", moduleBrowser,
						"dispatches_last_5s", glibDispatchCount)
				}
				glibDispatchCount = 0
				glibSummaryAt = now.Add(5 * time.Second)
			}
		}
		if appFinished && loop.host == nil && !shutdownRunning {
			return errors.Join(appErr, shutdownFailure)
		}
	}
}

func dispatchOnMain(fn func()) error {
	loop := activeMainThread.Load()
	if loop == nil {
		return ErrMainThreadLoopMissing
	}
	select {
	case loop.tasks <- fn:
		return nil
	default:
		return ErrHostBusy
	}
}
