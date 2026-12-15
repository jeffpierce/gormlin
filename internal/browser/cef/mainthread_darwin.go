//go:build darwin

package cef

/*
#include "shim.h"
void* shim_mac_main_pool_create(void);
void shim_mac_main_pool_drain(void* pool);
int shim_mac_stall_probe_install(void);
int shim_mac_menu_tracking_depth(void);
int shim_mac_menu_tracking_sessions(void);
*/
import "C"

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
)

// CEF on macOS requires the process main thread. RunMainThread must be
// invoked by main after Bootstrap and before ordinary Gormlin startup. It
// runs application startup on another goroutine while CEF initialization,
// browser commands, native callbacks and its external pump stay here.
type mainThreadLoop struct {
	tasks       chan func()
	host        *Host // only accessed on the locked main thread
	engineState cefEngineState
	application context.Context
	watch       *mainThreadWatch // stage attribution; begin/end on this thread only
	tracking    trackingLoop     // AppKit tracking-loop service accounting, this thread only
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

var ErrMainThreadLoopMissing = errors.New("cef: macOS main-thread loop is not running")

// ApplicationContext owns application resources. Quit is a separate request;
// this lifetime ends only after the application has retired its native owners.
func ApplicationContext() context.Context {
	if loop := activeMainThread.Load(); loop != nil {
		return loop.application
	}
	return context.Background()
}

func RunMainThread(run func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if run == nil {
		return errors.New("cef: nil application entry")
	}
	terminationSignals := make(chan os.Signal, 2)
	signal.Notify(terminationSignals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(terminationSignals)
	application, cancelApplication := context.WithCancel(context.Background())
	defer cancelApplication()
	loop := &mainThreadLoop{tasks: make(chan func(), 64), application: application}
	if !activeMainThread.CompareAndSwap(nil, loop) {
		return errors.New("cef: macOS main-thread loop already running")
	}
	defer activeMainThread.CompareAndSwap(loop, nil)
	// Install the native menu before config/profile/provider startup. AppKit
	// events must remain serviceable while that work runs on its goroutine.
	if C.shim_mac_app_init() == 0 {
		return errors.New("cef: macOS application initialization failed")
	}
	// NSApp exists; CEF initialization calls finishLaunching later.
	runApplicationCreatedHooks()
	installTrackingPump()
	if C.shim_mac_stall_probe_install() == 0 {
		slog.Warn("cef.mainthread.menu_probe_unavailable", "module", moduleBrowser, "receipt", true,
			"effect", "stall lines cannot say whether a menu tracking loop held the thread")
	}
	loop.watch = newMainThreadWatch(
		func() int { return int(C.shim_mac_menu_tracking_depth()) },
		func() int { return int(C.shim_mac_menu_tracking_sessions()) })
	go loop.watch.run(loop.watch.stop)
	defer loop.watch.stopAndJoin()
	appDone := make(chan error, 1)
	go func() { appDone <- run() }()
	shutdownDone := make(chan error, 1)
	shutdownRunning := false
	startShutdown := func(h *Host) {
		if h == nil || shutdownRunning {
			return
		}
		shutdownRunning = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			shutdownDone <- h.Shutdown(ctx)
		}()
	}
	ticker := time.NewTicker(4 * time.Millisecond)
	defer ticker.Stop()
	var appErr error
	appFinished := false
	for {
		// Registered before a startup task can publish Host.Retired. The final
		// observer join includes this turn's watch.end and native-release tails.
		bodyDone := loop.watch.retainBody()
		// Native autoreleases from commands and CEF work must drain before
		// the next iteration, not wait for an unrelated AppKit event.
		pool := C.shim_mac_main_pool_create()
		var commands, browserStops <-chan *doRequest
		var restores <-chan Handle
		var wakes <-chan struct{}
		var stopping <-chan struct{}
		if h := loop.host; h != nil {
			stopping = h.stopCh
			if loop.engineState == cefEngineActive {
				commands, browserStops = h.cmdCh, h.browserStopCh
				restores = h.axReads.restores
				wakes = h.pump.wake
			}
		}
		select {
		case task := <-loop.tasks:
			loop.watch.begin(mainStageTask, nil)
			task()
			loop.watch.end()
		case req := <-browserStops:
			loop.executeNativeDispatch(req)
		case req := <-commands:
			if stop := loop.host.takeBrowserStop(); stop != nil {
				loop.executeNativeDispatch(stop)
			}
			loop.executeNativeDispatch(req)
		case handle := <-restores:
			loop.watch.begin(mainStageCEFWork, nil)
			loop.host.restorePlatformAccessibility(handle)
			loop.watch.end()
		case <-wakes:
			if loop.host != nil && loop.engineState == cefEngineActive {
				loop.watch.begin(mainStageCEFWork, nil)
				loop.host.pump.fire()
				loop.watch.end()
			}
		case <-ticker.C:
			if loop.host != nil && loop.engineState == cefEngineActive {
				loop.watch.begin(mainStageCEFWork, nil)
				loop.host.pump.fire()
				loop.watch.end()
			}
			// Final observer retirement also fences new AppKit callback bodies
			// in the pre-initialize failure case, whose engine never became active.
			if loop.engineState != cefEngineRetired && bodyDone != nil {
				loop.watch.begin(mainStageAppKit, nil)
				C.shim_mac_pump_events()
				loop.watch.end()
				loop.endTracking()
			}
		case <-stopping:
			h := loop.host
			h.closeDispatch()
			loop.host = nil
		case observedSignal := <-terminationSignals:
			if bodyDone != nil {
				slog.Info("cef.application_quit.signal_received", "module", moduleBrowser,
					"receipt", true, "signal", observedSignal.String(),
					"host_created", loop.host != nil, "application_finished", appFinished)
			}
			goCefApplicationQuitRequested()
			if appFinished {
				startShutdown(loop.host)
			}
		case err := <-shutdownDone:
			shutdownRunning = false
			if err != nil {
				if loop.host != nil {
					if bodyDone != nil {
						loop.host.log.Error("cef.application_quit.shutdown_failed",
							"module", moduleBrowser, "receipt", true, "cause", err)
					}
					C.shim_mac_app_termination_complete(0)
				} else {
					appErr = errors.Join(appErr, err)
				}
			}
		case err := <-appDone:
			appErr = err
			appFinished = true
			appDone = nil
			startShutdown(loop.host)
		}
		C.shim_mac_main_pool_drain(pool)
		if bodyDone != nil {
			bodyDone()
		}
		// stopCh retires dispatch before Shutdown finishes its child-process
		// observation. Main may not exit before that reply; AppKit Quit has
		// already returned to this pump without a nested termination loop.
		if appFinished && loop.host == nil && !shutdownRunning {
			C.shim_mac_app_termination_complete(1)
			return appErr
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
