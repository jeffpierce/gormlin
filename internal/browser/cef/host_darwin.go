//go:build darwin

package cef

/*
#cgo CFLAGS: -std=c11
#include <pthread.h>
#include "shim.h"
static unsigned long long shim_thread_id(void) {
  unsigned long long id = 0;
  pthread_threadid_np(NULL, &id);
  return id;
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
	ParentHWND     uintptr // legacy field; CEF Views never consumes it on Mac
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
	dispatchSequence     atomic.Uint64
	pagePermissionPolicy atomic.Pointer[pagePermissionPolicyReader]

	stopCh            chan struct{}
	doneCh            chan struct{}
	stopOnce          sync.Once
	shutdownMu        sync.Mutex
	windowClosing     chan struct{}
	windowClosingOnce sync.Once
	windowClosed      chan struct{}
	windowClosedOnce  sync.Once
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
		windowClosing: make(chan struct{}),
		windowClosed:  make(chan struct{}),
		windowBounds:  make(chan WindowBounds, 1),
		handles:       make(map[Handle]struct{}),
		closeWaiters:  make(map[Handle][]chan struct{}),
		closedAcks:    make(map[Handle]struct{}),
		rendererGone:  make(map[Handle]RenderGoneInfo),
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
		// The caller can cancel while this task waits behind native events.
		// Never initialize a late host after Quit has retired startup.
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
		prepareSafeStorage(filepath.Dir(opts.CachePath), h.log, &profileStore)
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
			ready <- fmt.Errorf("cef: macOS shim_start failed rc=%d native_error=%d",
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
		h.log.Info("cef.host.start", "module", moduleBrowser, "receipt", true,
			"thread_id", h.threadID, "content_cache_path", opts.CachePath,
			"shell_cache_path", opts.ShellCachePath,
			"remote_debugging_port", 0, "window_owner", "cef_views",
			// CONFIGURED, not observed: the mechanism is Chromium's Seatbelt and
			// shim_start leaves no_sandbox at 0. Whether each helper really
			// entered it is that helper's own CEF_SANDBOX line in cef.log
			// (shim_core_darwin.c init_helper_sandbox: outcome, cause,
			// observed); a refusal also reaches cef.renderer.terminated as
			// exit_cause. Field names match the Windows receipt.
			"process_sandbox", "chromium_seatbelt",
			"sandbox_enabled", true, "sandbox_cause", "",
			"helper_sandbox_receipts", opts.LogPath,
			"profile_store", profileStore.Store, "profile_store_cause", profileStore.Cause,
			"profile_key_item", profileStore.KeyItem, "profile_key_holder", profileStore.KeyHolder,
			"profile_key_outcome", profileStore.KeyOutcome,
			"process_switches", callhomeSwitches(), "net_log", os.Getenv(EnvNetLog))
		ready <- ctx.Err()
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
