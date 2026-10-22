//go:build windows

package main

import (
	"fmt"
	"unsafe"
)

var getGUIThreadInfo = user32.NewProc("GetGUIThreadInfo")
var monitorFromWindow = user32.NewProc("MonitorFromWindow")
var getMonitorInfo = user32.NewProc("GetMonitorInfoW")

type guiThreadInfo struct {
	Size, Flags                                        uint32
	Active, Focus, Capture, MenuOwner, MoveSize, Caret uintptr
	CaretRect                                          rect
}

type guiThreadState struct {
	Active  string `json:"active_hwnd"`
	Focus   string `json:"focus_hwnd"`
	Capture string `json:"capture_hwnd"`
	Flags   uint32 `json:"flags"`
	Error   string `json:"error,omitempty"`
}

func readGUIThread(tid uint32) guiThreadState {
	if tid == 0 {
		return guiThreadState{Error: "window has no thread identity"}
	}
	i := guiThreadInfo{}
	i.Size = uint32(unsafe.Sizeof(i))
	ok, _, err := getGUIThreadInfo.Call(uintptr(tid), uintptr(unsafe.Pointer(&i)))
	if ok == 0 {
		return guiThreadState{Error: fmt.Sprintf("GetGUIThreadInfo: %v", err)}
	}
	return guiThreadState{Active: fmt.Sprintf("0x%x", i.Active), Focus: fmt.Sprintf("0x%x", i.Focus),
		Capture: fmt.Sprintf("0x%x", i.Capture), Flags: i.Flags}
}

type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

// These assertions measure the custom non-client-frame contract, not rendered
// title text. A maximized client must cover the monitor work area; a restored
// client starts at the outer window top without an OS-caption-height band.
func geometryReceipt(r *recorder, hwnd uintptr, action string, s windowState) bool {
	gap := s.ClientOrigin.Y - s.WindowRect.Top
	if !s.Zoomed {
		ok := !s.Iconic && len(s.GeometryErrors) == 0 && gap == 0
		r.emit(action+"_caption_geometry", map[string]any{"caption_band_px": gap, "expected_band_px": 0, "matches": ok})
		return ok
	}
	monitor, _, err := monitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
	if monitor == 0 {
		r.emit(action+"_monitor_error", fmt.Sprintf("MonitorFromWindow: %v", err))
		return false
	}
	i := monitorInfo{}
	i.Size = uint32(unsafe.Sizeof(i))
	ok, _, err := getMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&i)))
	if ok == 0 {
		r.emit(action+"_monitor_error", fmt.Sprintf("GetMonitorInfoW: %v", err))
		return false
	}
	w, h := s.ClientRect.Right-s.ClientRect.Left, s.ClientRect.Bottom-s.ClientRect.Top
	ww, wh := i.Work.Right-i.Work.Left, i.Work.Bottom-i.Work.Top
	matches := len(s.GeometryErrors) == 0 && s.ClientOrigin.X == i.Work.Left && s.ClientOrigin.Y == i.Work.Top && w == ww && h == wh
	r.emit(action+"_caption_geometry", map[string]any{
		"caption_band_px": gap, "work_area": i.Work, "client_origin": s.ClientOrigin,
		"client_width": w, "client_height": h, "work_width": ww, "work_height": wh, "matches": matches,
	})
	return matches
}
