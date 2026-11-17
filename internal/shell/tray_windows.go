//go:build windows

package shell

import (
	"fmt"
	"log/slog"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// The notification-area icon lives on its own locked OS thread with a hidden
// window; CEF keeps the main window's message pump. The icon is the
// application icon resource (id 1) linked into gormlin.exe.

const (
	trayIconID       = 1
	trayClassName    = "GormlinTrayWindow"
	trayStartTimeout = 5 * time.Second
	trayStopTimeout  = 2 * time.Second
)

type tray struct {
	shell          *Shell
	hwnd           windows.HWND
	icon           windows.Handle
	tip            atomic.Pointer[string]
	source         atomic.Pointer[TrayStatusSource]
	stop           chan struct{}
	stopOnce       sync.Once
	readyWindow    chan struct{}
	done           chan struct{}
	taskbarCreated uint32
	// wake is raised when the work counts may have changed (TrayStatusChanged).
	wake *statewatch.Signal
	// recreated runs when Explorer restarts and rebuilds the taskbar.
	recreated atomic.Pointer[func()]
}

var activeTray atomic.Pointer[tray]

// startTray adds the notification icon. Called once, when the main window exists.
func (s *Shell) startTray() error {
	t := &tray{shell: s, stop: make(chan struct{}), done: make(chan struct{}), readyWindow: make(chan struct{}), wake: statewatch.NewSignal()}
	if !activeTray.CompareAndSwap(nil, t) {
		return fmt.Errorf("shell: tray icon already started")
	}
	s.tray = t
	ready := make(chan error, 1)
	go t.run(ready)
	select {
	case err := <-ready:
		if err != nil {
			return err
		}
	case <-time.After(trayStartTimeout):
		t.requestStop()
		return fmt.Errorf("shell: tray icon thread did not start within %s", trayStartTimeout)
	}
	go followTrayStatus(t.stop, t.wake.C(), func() TrayStatusSource {
		if p := t.source.Load(); p != nil {
			return *p
		}
		return nil
	}, t.publish)
	return nil
}

// SetTrayStatusSource names where the tooltip and menu status line read from.
func (s *Shell) SetTrayStatusSource(src TrayStatusSource) {
	if s == nil || s.tray == nil || src == nil {
		return
	}
	s.tray.source.Store(&src)
	s.tray.wake.Raise()
}

// TrayStatusChanged says the work counts the tray shows may have changed.
func (s *Shell) TrayStatusChanged() {
	if s != nil && s.tray != nil {
		s.tray.wake.Raise()
	}
}

// OnTaskbarRecreated names what runs when Explorer restarts and rebuilds the
// taskbar, which drops every overlay a window had set.
func (s *Shell) OnTaskbarRecreated(fn func()) {
	if s != nil && s.tray != nil && fn != nil {
		s.tray.recreated.Store(&fn)
	}
}

// stopTray removes the icon and waits (bounded) for the tray thread.
func (s *Shell) stopTray() {
	t := s.tray
	if t == nil {
		return
	}
	t.requestStop()
	select {
	case <-t.done:
	case <-time.After(trayStopTimeout):
		slog.Warn("shell.tray.stop_timeout", "effect", "tray_thread_left_running", seam.LogKeyModule, string(seam.ModuleShell), "waited", trayStopTimeout.String())
	}
}

func (t *tray) requestStop() {
	t.stopOnce.Do(func() { close(t.stop) })
	select {
	case <-t.readyWindow:
		select {
		case <-t.done:
			return
		default:
		}
		if err := postMessage(t.hwnd, wmTrayStop); err != nil {
			slog.Warn("shell.tray.stop_post_failed", "effect", "tray_stop_pending", "cause", err)
		}
	default: // run observes cancellation after late creation, on its OS thread.
	}
}

func (t *tray) publish(text string) {
	t.tip.Store(&text)
	if err := postMessage(t.hwnd, wmTrayRefresh); err != nil {
		slog.Warn("shell.tray.refresh_post_failed", "effect", "tray_tooltip_stale", seam.LogKeyModule, string(seam.ModuleShell), "cause", err)
	}
}

func (t *tray) currentTip() string {
	if p := t.tip.Load(); p != nil {
		return *p
	}
	return "Gormlin"
}

func (t *tray) data() *notifyIconData {
	d := &notifyIconData{size: uint32(unsafe.Sizeof(notifyIconData{})), hwnd: t.hwnd, id: trayIconID,
		flags: nifMessage | nifIcon | nifTip, callbackMessage: wmTrayEvent, icon: t.icon}
	tip := windows.StringToUTF16(t.currentTip())
	if len(tip) > trayTipLimit {
		tip = append(tip[:trayTipLimit], 0)
	}
	copy(d.tip[:], tip)
	return d
}

func (t *tray) run(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)
	defer activeTray.CompareAndSwap(t, nil)
	if err := t.create(); err != nil {
		ready <- err
		return
	}
	close(t.readyWindow)
	select {
	case <-t.stop:
		procDestroyWindow.Call(uintptr(t.hwnd))
		ready <- fmt.Errorf("shell: tray startup cancelled")
		return
	default:
	}
	slog.Info("shell.tray.added", seam.LogKeyModule, string(seam.ModuleShell), "receipt", true,
		"tray_window", fmt.Sprintf("0x%X", uintptr(t.hwnd)))
	ready <- nil
	var m winMsg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	slog.Info("shell.tray.removed", seam.LogKeyModule, string(seam.ModuleShell), "receipt", true)
}

func (t *tray) create() error {
	module, _, err := procGetModuleHandle.Call(0)
	if module == 0 {
		return fmt.Errorf("shell: tray module handle: %w", err)
	}
	instance := windows.Handle(module)
	cx, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	cy, _, _ := procGetSystemMetrics.Call(smCySmIcon)
	icon, _, err := procLoadImage.Call(uintptr(instance), uintptr(trayIconID), imageIcon, cx, cy, lrShared)
	if icon == 0 {
		return fmt.Errorf("shell: tray application icon resource unavailable: %w", err)
	}
	t.icon = windows.Handle(icon)
	name, _ := windows.UTF16PtrFromString(trayClassName)
	class := wndClassEx{size: uint32(unsafe.Sizeof(wndClassEx{})), wndProc: windows.NewCallback(trayWndProc),
		instance: instance, className: name}
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&class))); r == 0 && err != windows.ERROR_CLASS_ALREADY_EXISTS {
		return fmt.Errorf("shell: tray window class: %w", err)
	}
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
		0, 0, 0, 0, 0, 0, 0, uintptr(instance), 0)
	if hwnd == 0 {
		return fmt.Errorf("shell: tray window: %w", err)
	}
	t.hwnd = windows.HWND(hwnd)
	msg, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(msg)))
	t.taskbarCreated = uint32(r)
	if err := notifyIcon(nimAdd, t.data()); err != nil {
		procDestroyWindow.Call(hwnd)
		return fmt.Errorf("shell: add notification icon: %w", err)
	}
	return nil
}
