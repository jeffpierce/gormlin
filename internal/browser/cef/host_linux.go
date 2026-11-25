//go:build linux

package cef

/*
#cgo CFLAGS: -std=c11 -D_GNU_SOURCE
#cgo pkg-config: x11 xext
#include <sys/syscall.h>
#include <sys/types.h>
#include "shim.h"
extern long syscall(long number, ...);
static unsigned long long shim_thread_id(void) {
  return (unsigned long long)syscall(SYS_gettid);
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
)

type Handle int32
type Rect struct{ X, Y, W, H int32 }

type Options struct {
	Title          string
	ParentHWND     uintptr // legacy field; CEF Views never consumes it on Linux
	CachePath      string
	ShellCachePath string
	LogPath        string
	Log            *slog.Logger
}

var (
	ErrHostBusy   = errors.New("cef: host command queue is full")
	ErrHostClosed = errors.New("cef: host is closed")
)

type Host struct {
	life  hostLifecycle
	opts  Options
	log   *slog.Logger
	pump  *pump
	views bool

	cmdCh                chan *doRequest
	browserStopCh        chan *doRequest
	events               chan Event
	reads                readState
	axReads              axReadState
	dispatchMu           sync.Mutex
	dispatchClosing      bool
	shutdownAdmission    bool
	shutdownActive       bool
	nativeCloseGate      bool
	nativeQuitAsking     bool // the shell's close waits on pages that may ask the person
	dispatchSequence     atomic.Uint64
	pagePermissionPolicy atomic.Pointer[pagePermissionPolicyReader]
	shutdownMu           sync.Mutex

	stopCh            chan struct{}
	doneCh            chan struct{}
	stopOnce          sync.Once
	windowClosing     chan struct{}
	windowClosingOnce sync.Once
	windowClosed      chan struct{}
	windowClosedOnce  sync.Once
	closeAttemptSeq   atomic.Uint64
	closeAttemptWake  chan struct{}
	windowBounds      chan WindowBounds
	threadID          uint64

	mu              sync.Mutex
	handles         map[Handle]struct{}
	closeWaiters    map[Handle][]chan struct{}
	closedAcks      map[Handle]struct{}
	rendererGone    map[Handle]RenderGoneInfo
	shellObserverMu sync.Mutex
	shellObserver   *shellEventObserver
}

// Start marshals CEF initialization onto RunMainThread's locked process-main
// thread. Callers must use the returned Host for every subsequent CEF action.
func AllocateHost(opts Options) (*Host, error) {
	if err := validateContextOptions(&opts); err != nil {
		return nil, err
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	h := &Host{
		opts: opts, log: opts.Log, pump: newPump(opts.Log),
		cmdCh: make(chan *doRequest, 64), browserStopCh: make(chan *doRequest, browserStopQueueCapacity), events: make(chan Event, 256),
		stopCh: make(chan struct{}), doneCh: make(chan struct{}),
		windowClosing:    make(chan struct{}),
		windowClosed:     make(chan struct{}),
		closeAttemptWake: make(chan struct{}, 1),
		windowBounds:     make(chan WindowBounds, 1),
		handles:          make(map[Handle]struct{}),
		closeWaiters:     make(map[Handle][]chan struct{}),
		closedAcks:       make(map[Handle]struct{}),
		rendererGone:     make(map[Handle]RenderGoneInfo),
	}
	h.initLifecycle()
	return h, nil
}

func Start(ctx context.Context, opts Options) (*Host, error) {
	h, err := AllocateHost(opts)
	if err != nil {
		return nil, err
	}
	return h, h.Start(ctx)
}

func (h *Host) Start(ctx context.Context) error {
	opts := h.opts
	_ = opts
	h.life.startMu.Lock()
	if h.life.started {
		h.life.startMu.Unlock()
		return errors.New("cef: host already started")
	}
	h.life.started = true
	h.life.startMu.Unlock()
	if err := h.claimProcessLifetime(); err != nil {
		h.closeDispatch()
		return err
	}
	ready := make(chan error, 1)
	err := dispatchOnMain(func() {
		if err := ctx.Err(); err != nil {
			h.closeDispatch()
			ready <- err
			return
		}
		loop := activeMainThread.Load()
		if loop == nil || loop.host != nil || loop.engineState != cefEngineNotStarted {
			h.closeDispatch()
			ready <- errors.New("cef: main thread already owns a host")
			return
		}
		loop.host = h
		h.threadID = uint64(C.shim_thread_id())
		setActiveHost(h)
		profileStore, storeErr := PrepareProfileStore()
		if storeErr != nil {
			clearActiveHost(h)
			loop.host = nil
			h.closeDispatch()
			ready <- storeErr
			return
		}
		cache := utf16Units(opts.CachePath)
		root := utf16Units(filepath.Dir(opts.CachePath))
		shell := utf16Units(opts.ShellCachePath)
		logf := utf16Units(opts.LogPath)
		C.shim_lifecycle_initialize(C.uint64_t(h.life.epoch))
		rc := int(C.shim_start(u16ptr(cache), C.int(len(cache)),
			u16ptr(root), C.int(len(root)), u16ptr(shell), C.int(len(shell)),
			u16ptr(logf), C.int(len(logf))))
		runtime.KeepAlive(cache)
		runtime.KeepAlive(root)
		runtime.KeepAlive(shell)
		runtime.KeepAlive(logf)
		if rc != 0 {
			ready <- fmt.Errorf("cef: Linux shim_start failed rc=%d native_error=%d",
				rc, uint32(C.shim_last_error()))
			var state C.shim_lifecycle_snapshot_t
			C.shim_lifecycle_snapshot(&state)
			if state.initialized != 0 {
				loop.engineState = cefEngineActive
			} else {
				clearActiveHost(h)
				loop.host = nil
				h.closeDispatch()
			}
			return
		}
		loop.engineState = cefEngineActive
		h.log.Info("cef.host.signals", "module", moduleBrowser, "receipt", true,
			"effect", "Go quit-signal handlers restored after CEF initialization",
			"replaced_mask", int(C.shim_signals_replaced()), "mask_bits", "1=SIGTERM 2=SIGINT",
			"onstack_added", onstackAddedSignals(),
			"onstack_effect", "CEF signal handlers now run on the thread's signal stack, not on a goroutine stack")
		h.log.Info("cef.host.start", "module", moduleBrowser, "receipt", true,
			"thread_id", h.threadID, "content_cache_path", opts.CachePath,
			"shell_cache_path", opts.ShellCachePath,
			"remote_debugging_port", 0, "window_owner", "cef_views",
			"profile_store", profileStore.Store, "profile_store_cause", profileStore.Cause,
			"process_switches", callhomeSwitches(), "net_log", os.Getenv(EnvNetLog),
			"location_provider", "enable-features="+linuxLocationFeatures())
		ready <- nil
	})
	if err != nil {
		h.closeDispatch()
		return err
	}
	select {
	case err := <-ready:
		if err != nil {
			return err
		}
		if err := h.waitRequestContexts(ctx); err != nil {
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *Host) Events() <-chan Event { return h.events }
