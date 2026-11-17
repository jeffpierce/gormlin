//go:build windows

package shell

import (
	"log/slog"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	trayMenuShow = 1
	trayMenuInfo = 2
	trayMenuQuit = 3
)

func trayWndProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	t := activeTray.Load()
	if t != nil {
		switch {
		case msg == wmTrayEvent:
			switch uint32(lParam & 0xFFFF) {
			case wmLButtonUp:
				t.showMainWindow()
			case wmRButtonUp:
				t.openMenu()
			}
			return 0
		case msg == wmTrayRefresh:
			if err := notifyIcon(nimModify, t.data()); err != nil {
				slog.Warn("shell.tray.modify_failed", "effect", "tray_tooltip_stale", seam.LogKeyModule, string(seam.ModuleShell), "cause", err)
			}
			return 0
		case msg == wmTrayStop:
			procDestroyWindow.Call(uintptr(hwnd))
			return 0
		case t.taskbarCreated != 0 && msg == t.taskbarCreated:
			// Explorer restarted and dropped its icons and taskbar overlays.
			if err := notifyIcon(nimAdd, t.data()); err != nil {
				slog.Warn("shell.tray.readd_failed", "effect", "tray_icon_missing", seam.LogKeyModule, string(seam.ModuleShell), "cause", err)
			}
			if fn := t.recreated.Load(); fn != nil {
				go (*fn)()
			}
			return 0
		case msg == wmDestroy:
			if err := notifyIcon(nimDelete, t.data()); err != nil {
				slog.Warn("shell.tray.delete_failed", "effect", "tray_icon_left_behind", seam.LogKeyModule, string(seam.ModuleShell), "cause", err)
			}
			procPostQuitMessage.Call(0)
			return 0
		}
	}
	r, _, _ := procDefWindowProc.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

// showMainWindow restores the window when minimized and brings it forward.
func (t *tray) showMainWindow() {
	h := uintptr(t.shell.hwnd)
	show := uintptr(swShow)
	if r, _, _ := procIsIconic.Call(h); r != 0 {
		show = swRestore
	}
	procShowWindow.Call(h, show)
	r, _, err := procSetForegroundWindow.Call(h)
	slog.Info("shell.tray.show", seam.LogKeyModule, string(seam.ModuleShell), "receipt", true,
		"restored", show == swRestore, "foreground", r != 0, "cause", err)
}

func (t *tray) openMenu() {
	menu, _, err := procCreatePopupMenu.Call()
	if menu == 0 {
		slog.Warn("shell.tray.menu_failed", "effect", "tray_menu_not_shown", seam.LogKeyModule, string(seam.ModuleShell), "cause", err)
		return
	}
	defer procDestroyMenu.Call(menu)
	add := func(flags, id uintptr, text string) {
		p, _ := windows.UTF16PtrFromString(text)
		procAppendMenu.Call(menu, flags, id, uintptr(unsafe.Pointer(p)))
	}
	add(mfString, trayMenuShow, "Show Gormlin")
	add(mfString|mfGrayed, trayMenuInfo, t.currentTip())
	procAppendMenu.Call(menu, mfSeparator, 0, 0)
	add(mfString, trayMenuQuit, "Quit Gormlin")
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// The owner must be foreground or the menu will not dismiss on outside click.
	procSetForegroundWindow.Call(uintptr(t.hwnd))
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmReturn|tpmRight|tpmBottom, uintptr(pt.x), uintptr(pt.y), 0, uintptr(t.hwnd), 0)
	procPostMessage.Call(uintptr(t.hwnd), wmNull, 0, 0)
	switch cmd {
	case trayMenuShow:
		t.showMainWindow()
	case trayMenuQuit:
		slog.Info("shell.tray.quit", seam.LogKeyModule, string(seam.ModuleShell), "receipt", true)
		go func() {
			if err := t.shell.Close(); err != nil {
				slog.Warn("shell.tray.quit_failed", "effect", "quit_from_tray_did_not_complete", seam.LogKeyModule, string(seam.ModuleShell), "cause", err)
			}
		}()
	}
}
