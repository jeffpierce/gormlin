//go:build darwin

package shell

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
void gormlin_shell_mac_tray_add(const char* text);
void gormlin_shell_mac_tray_set_text(const char* text);
void gormlin_shell_mac_tray_remove(void);
*/
import "C"

import (
	"fmt"
	"log/slog"
	"sync/atomic"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// The menu-bar item is an NSStatusItem owned by tray_darwin.m and created on
// the AppKit main thread. It mirrors the Windows tray: "Show Gormlin" brings
// the window forward, a disabled line and the tooltip carry the status text,
// and "Quit Gormlin" closes the window. The process has one Shell, so the tray
// state is package-level.

type macTray struct {
	shell  *Shell
	source atomic.Pointer[TrayStatusSource]
	stop   chan struct{}
	// wake is raised when the work counts may have changed (TrayStatusChanged).
	wake *statewatch.Signal
}

var activeMacTray atomic.Pointer[macTray]

// startTray adds the menu-bar item. Called once, when the window exists. The
// item is created asynchronously on the main thread; goShellMacTrayAdded
// reports whether it exists.
func (s *Shell) startTray() error {
	t := &macTray{shell: s, stop: make(chan struct{}), wake: statewatch.NewSignal()}
	if !activeMacTray.CompareAndSwap(nil, t) {
		return fmt.Errorf("shell: menu-bar item already started")
	}
	text := C.CString("Gormlin")
	defer C.free(unsafe.Pointer(text))
	C.gormlin_shell_mac_tray_add(text)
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
	t := activeMacTray.Load()
	if s == nil || t == nil || src == nil {
		return
	}
	t.source.Store(&src)
	t.wake.Raise()
}

// TrayStatusChanged says the work counts the menu-bar item shows may have changed.
func (s *Shell) TrayStatusChanged() {
	if t := activeMacTray.Load(); s != nil && t != nil {
		t.wake.Raise()
	}
}

// OnTaskbarRecreated has nothing to follow on macOS: the Dock keeps its badge.
func (s *Shell) OnTaskbarRecreated(func()) {}

// stopTray removes the menu-bar item.
func (s *Shell) stopTray() {
	t := activeMacTray.Swap(nil)
	if t == nil {
		return
	}
	close(t.stop)
	C.gormlin_shell_mac_tray_remove()
}

func (t *macTray) publish(text string) {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.gormlin_shell_mac_tray_set_text(c)
}

//export goShellMacTrayAdded
func goShellMacTrayAdded(ok C.int) {
	if ok == 0 {
		slog.Warn("shell.tray.add_failed", "effect", "no_tray_icon", seam.LogKeyModule, string(seam.ModuleShell),
			"cause", "application icon unavailable on the main thread")
		return
	}
	slog.Info("shell.tray.added", seam.LogKeyModule, string(seam.ModuleShell), "receipt", true)
}

//export goShellMacTrayQuit
func goShellMacTrayQuit() {
	t := activeMacTray.Load()
	if t == nil {
		return
	}
	slog.Info("shell.tray.quit", seam.LogKeyModule, string(seam.ModuleShell), "receipt", true)
	go func() {
		if err := t.shell.Close(); err != nil {
			slog.Warn("shell.tray.quit_failed", "effect", "quit_from_tray_did_not_complete", seam.LogKeyModule, string(seam.ModuleShell), "cause", err)
		}
	}()
}
