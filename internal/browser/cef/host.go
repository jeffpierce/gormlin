//go:build windows

package cef

// host.go -- the CEF host thread lifecycle: Start/run, bounded command
// admission (Do), and the typed event fan-out's Host-side half
// (dispatchEvent). See pump.go for the external pump, CreateBrowser/Close/
// Shutdown, and the shutdown process check; see events.go for Event
// decoding, the browser control commands built on Do, and goCefEvent.
//
// THREADING: the shell and browser are CEF Views surfaces on this one host
// thread. Start launches one goroutine (run) that locks its OS thread for the
// host lifetime. Every shim_* call executes on that thread, either during
// setup or through a closure admitted to cmdCh by Do.
import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

/*
#include "shim.h"
*/
import "C"

// Handle identifies one live browser, as returned by shim_create_browser.
type Handle int32

// Rect is a CEF Views bounds rectangle in DIP. Native HWND regions use
// physical client pixels and convert separately at that boundary.
type Rect struct {
	X, Y, W, H int32
}

// Options configures Start.
type Options struct {
	// Title is the initial native title for the CEF Views shell window.
	Title string
	// ParentHWND is the Win32 HWND the browser child is created under
	// (WS_CHILD, per D2). Owned by the caller; this package never destroys
	// it.
	ParentHWND uintptr
	CachePath  string
	// ShellCachePath is a disjoint sibling; empty selects "cef-shell".
	ShellCachePath string
	LogPath        string
	// Log receives every diagnostic this package emits, tagged
	// module=browser. Defaults to slog.Default() if nil.
	Log *slog.Logger
}

var (
	// ErrHostBusy is returned by Do when cmdCh is at capacity. The caller
	// is never blocked waiting for room -- Do refuses immediately instead.
	ErrHostBusy = errors.New("cef: host command queue is full")
	// ErrHostClosed is returned by Do (and by operations built on it) once
	// the host thread has exited.
	ErrHostClosed = errors.New("cef: host is closed")
)

// Host owns the CEF host thread: its command queue, its pump, its live
// browser handles, and its event fan-out. Exactly one Host runs per process
// (see events.go's activeHost doc comment for why the shim's C ABI makes
// that the natural shape here).
type Host struct {
	opts Options
	log  *slog.Logger
	pump *pump
	// views is set on the owner thread after CreateShellWindow succeeds.
	// The new CEF-owned window path retains the old embedded path until its
	// callers have migrated; browser creation checks this flag on that thread.
	views bool

	cmdCh            chan *doRequest
	events           chan Event
	reads            readState
	axReads          axReadState
	caption          captionObservationState
	dispatchMu       sync.Mutex
	dispatchClosing  bool
	dispatchSequence atomic.Uint64

	stopCh            chan struct{}
	doneCh            chan struct{}
	stopOnce          sync.Once
	windowClosing     chan struct{}
	windowClosingOnce sync.Once
	windowClosed      chan struct{}
	windowClosedOnce  sync.Once
	windowBounds      chan WindowBounds
	taskbarReady      chan struct{}
	taskbarReadyOnce  sync.Once

	// threadID is written once by run(), on the host thread, before ready
	// is signalled; every reader (diagnostics) reads it after Start has
	// returned, so no lock is needed for it.
	threadID uint32

	// handles and closeWaiters are both guarded by mu: handles is written
	// by dispatchEvent on CREATED/BEFORECLOSE (an arbitrary CEF-internal
	// thread) and read by Shutdown (caller goroutine); closeWaiters is
	// written by Close (caller goroutine, registering a wait) and by
	// dispatchEvent delivering BEFORECLOSE, which must close and remove
	// the waiter. closedAcks records a BeforeClose that arrived before a
	// later Close call could register its waiter; CREATED clears a reused slot.
	// rendererGone is also guarded by mu: dispatchEvent writes it on
	// RENDERGONE (arbitrary CEF thread) and clears it on CREATED/LOADSTART,
	// while command admission reads it from caller goroutines (crash.go).
	mu                sync.Mutex
	handles           map[Handle]struct{}
	attachmentMu      sync.Mutex
	attachmentIntents map[attachmentIntentKey]attachmentIntent
	closeWaiters      map[Handle][]chan struct{}
	closedAcks        map[Handle]struct{}
	rendererGone      map[Handle]RenderGoneInfo
	shellObserverMu   sync.Mutex
	shellObserver     *shellEventObserver
}

// Start launches the host thread and blocks until it is ready (COM
// initialized, thread ID logged) or setup failed. The returned Host becomes
// the process's activeHost for goCefEvent/goCefSchedulePump dispatch.
func Start(ctx context.Context, opts Options) (*Host, error) {
	if err := validateContextOptions(&opts); err != nil {
		return nil, err
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	h := &Host{
		opts:              opts,
		log:               opts.Log,
		pump:              newPump(opts.Log),
		cmdCh:             make(chan *doRequest, 64),
		events:            make(chan Event, 256),
		stopCh:            make(chan struct{}),
		doneCh:            make(chan struct{}),
		windowClosing:     make(chan struct{}),
		windowClosed:      make(chan struct{}),
		windowBounds:      make(chan WindowBounds, 1),
		taskbarReady:      make(chan struct{}),
		handles:           make(map[Handle]struct{}),
		attachmentIntents: make(map[attachmentIntentKey]attachmentIntent),
		closeWaiters:      make(map[Handle][]chan struct{}),
		closedAcks:        make(map[Handle]struct{}),
		rendererGone:      make(map[Handle]RenderGoneInfo),
	}

	ready := make(chan error, 1)
	go h.run(ready)

	select {
	case err := <-ready:
		if err != nil {
			return nil, err
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	setActiveHost(h)
	if err := h.waitRequestContexts(ctx); err != nil {
		return nil, h.cleanupAfterRequestContextFailure(err)
	}
	return h, nil
}

// run is the host thread body. It never returns control of this OS thread
// to the Go scheduler for reuse (LockOSThread with no matching Unlock): see
// the package doc comment above for why.
func (h *Host) run(ready chan<- error) {
	runtime.LockOSThread()
	defer h.closeDispatch()

	// This thread creates/owns every CEF browser object it issues shim_*
	// calls for, so it must hold its own COM apartment, same reasoning the
	// shell package documents for its STA (shell_windows.go:132-136).
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		ready <- fmt.Errorf("cef: CoInitializeEx(STA) failed on host thread: %w", err)
		return
	}
	defer windows.CoUninitialize()

	h.threadID = currentThreadID()
	h.pump.threadID.Store(h.threadID)
	h.log.Info("cef.host.thread", "module", moduleBrowser, "thread_id", h.threadID)

	// JOIN (w5b): the landed shim.h requires cef_initialize via shim_start
	// (cache_path/root_cache_path + log_file) on THIS thread before any
	// browser exists; the stand-in header this file was coded against had no
	// such call. The receipt names remote_debugging_port=0 because
	// shim_start asserts it in cef_settings_t (shim_core.c, ADR-0003).
	cache := utf16Units(h.opts.CachePath)
	root := utf16Units(filepath.Dir(h.opts.CachePath))
	shell := utf16Units(h.opts.ShellCachePath)
	logf := utf16Units(h.opts.LogPath)
	// Context setup emits synchronous request-context receipts through the
	// active host callback, before Start can return to its caller.
	profileStore, storeErr := PrepareProfileStore()
	if storeErr != nil {
		ready <- storeErr
		return
	}
	setActiveHost(h)
	rc := int(C.shim_start(u16ptr(cache), C.int(len(cache)),
		u16ptr(root), C.int(len(root)), u16ptr(shell), C.int(len(shell)),
		u16ptr(logf), C.int(len(logf))))
	runtime.KeepAlive(cache)
	runtime.KeepAlive(root)
	runtime.KeepAlive(shell)
	runtime.KeepAlive(logf)
	if rc != 0 {
		clearActiveHost(h)
		ready <- fmt.Errorf("cef: shim_start(cache=%q log=%q) failed rc=%d win32_error=%d",
			h.opts.CachePath, h.opts.LogPath, rc, uint32(C.shim_last_error()))
		return
	}
	h.log.Info("cef.host.start", "module", moduleBrowser, "receipt", true,
		"content_cache_path", h.opts.CachePath,
		"shell_cache_path", h.opts.ShellCachePath,
		"root_cache_path", filepath.Dir(h.opts.CachePath),
		"log_file", h.opts.LogPath,
		"remote_debugging_port", 0,
		"profile_store", profileStore.Store,
		"process_switches", processSwitches())

	ready <- nil

	statsTicker := time.NewTicker(5 * time.Second)
	defer statsTicker.Stop()
	native := newNativePump(h.log, h.threadID)
	defer close(native.stop)

	for {
		native.drain()
		wait := h.pump.nextWait()
		timer := time.NewTimer(wait)

		var fired bool
		select {
		case req := <-h.cmdCh:
			timer.Stop()
			h.executeRequest(req)
		case <-h.pump.wake:
			timer.Stop()
			fired = true
		case <-statsTicker.C:
			timer.Stop()
			h.logCadence()
			native.logCadence()
		case <-timer.C:
			fired = true
		case <-h.stopCh:
			timer.Stop()
			return
		}
		if fired {
			// Drain the native Windows queue before CEF work, as the official
			// external-pump contract requires both on this UI thread.
			native.drain()
			h.pump.fire()
		}
	}
}

// logCadence emits the 5s pump-cadence-stats line the cef-host brief
// requires "every 5s while a browser exists". It logs unconditionally at a
// low level even with no browser live, since a silent gap in the 5s series
// is itself diagnostic (a wedged host thread stops producing this line).
func (h *Host) logCadence() {
	n := h.pump.takePumpCount()
	h.mu.Lock()
	live := len(h.handles)
	h.mu.Unlock()
	h.log.Info("cef.pump.cadence", "module", moduleBrowser,
		"calls_per_5s", n, "live_browsers", live)
}

// Events returns the channel every decoded engine event is delivered on.
func (h *Host) Events() <-chan Event { return h.events }

func currentThreadID() uint32 { return uint32(windows.GetCurrentThreadId()) }
