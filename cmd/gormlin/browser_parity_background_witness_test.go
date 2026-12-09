//go:build ceftrustedinput && windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"testing"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/computeruse"
	"golang.org/x/sys/windows"
)

func runBackgroundTabCaptureWitness(t *testing.T, w privateBrowserWitness, baseURL string, visible cef.Handle, visibleChild, visibleShell uint64, ownerPID uint32, printWindowBackend computeruse.Backend) {
	t.Helper()
	id, err := w.browser.createTabWith(w.ctx, baseURL+"/background", false, tabCreateOptions{background: true})
	if err != nil {
		t.Fatalf("create background screenshot target: %v", err)
	}
	var target cef.Handle
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		w.browser.mu.Lock()
		for candidate, tab := range w.browser.tabs {
			if tab.ID == id && !tab.Loading && tab.Title == "Background witness" {
				target = candidate
				break
			}
		}
		stillVisible := w.browser.activeHandle == visible
		w.browser.mu.Unlock()
		if target != 0 {
			if !stillVisible {
				t.Fatal("background tab creation changed the visible tab")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background fixture did not finish loading")
		}
	}
	pagePixels, screenshots := 0, 0
	for run := 1; run <= 5; run++ {
		shot, err := w.host.CaptureRenderer(w.ctx, target)
		if err != nil {
			t.Logf("background tab WGC run=%d error=%v", run, err)
			continue
		}
		img, err := png.Decode(bytes.NewReader(shot.PNG))
		if err != nil {
			t.Logf("background tab WGC run=%d decode_error=%v", run, err)
			continue
		}
		screenshots++
		pixel := colorAt(img, img.Bounds().Dx()-20, img.Bounds().Dy()-20)
		if pixel == "#228b22" {
			pagePixels++
		}
		t.Logf("background tab WGC run=%d size=%dx%d fixture_pixel=%s", run, img.Bounds().Dx(), img.Bounds().Dy(), pixel)
	}
	t.Logf("background tab WGC summary page_pixels=%d/5 screenshots=%d/5 visible_tab_unchanged=true", pagePixels, screenshots)
	targetWitness, canPrint := any(w.host).(interface {
		PrintHiddenWindowForWitness(context.Context, cef.Handle) ([]byte, bool, uint64, error)
	})
	if !canPrint {
		t.Log("background tab PrintWindow skipped: direct native witness hook unavailable in this baseline")
		return
	}
	pagePixels, screenshots = 0, 0
	var targetHWND uint64
	for run := 1; run <= 5; run++ {
		pngBytes, windowVisible, hwnd, err := targetWitness.PrintHiddenWindowForWitness(w.ctx, target)
		if err != nil {
			t.Logf("background tab PrintWindow run=%d error=%v", run, err)
			continue
		}
		targetHWND = hwnd
		img, err := png.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			t.Logf("background tab PrintWindow run=%d decode_error=%v", run, err)
			continue
		}
		screenshots++
		pixel := colorAt(img, img.Bounds().Dx()-20, img.Bounds().Dy()-20)
		if pixel == "#228b22" {
			pagePixels++
		}
		t.Logf("background tab PrintWindow run=%d hwnd=0x%x size=%dx%d child_hwnd_visible=%t fixture_pixel=%s", run, hwnd, img.Bounds().Dx(), img.Bounds().Dy(), windowVisible, pixel)
	}
	t.Logf("background tab PrintWindow summary page_pixels=%d/5 screenshots=%d/5 visible_tab_unchanged=true target_hwnd=0x%x visible_child_hwnd=0x%x", pagePixels, screenshots, targetHWND, visibleChild)
	if visibleShell != 0 && ownerPID != 0 && targetHWND != 0 {
		pagePixels, screenshots = 0, 0
		for run := 1; run <= 5; run++ {
			ctx, cancel := context.WithTimeout(w.ctx, 8*time.Second)
			img, err := printWindowCapture(ctx, printWindowBackend, visibleShell, ownerPID)
			cancel()
			if err != nil {
				t.Logf("background tab PrintWindow shell_crop run=%d error=%v", run, err)
				continue
			}
			img = childCrop(t, img, windows.HWND(targetHWND), windows.HWND(visibleShell))
			screenshots++
			pixel := colorAt(img, img.Bounds().Dx()-20, img.Bounds().Dy()-20)
			if pixel == "#228b22" {
				pagePixels++
			}
			t.Logf("background tab PrintWindow shell_crop run=%d size=%dx%d fixture_pixel=%s", run, img.Bounds().Dx(), img.Bounds().Dy(), pixel)
		}
		t.Logf("background tab PrintWindow shell_crop summary page_pixels=%d/5 screenshots=%d/5 visible_tab_unchanged=true", pagePixels, screenshots)
	}
	if targetHWND == 0 || targetHWND == visibleChild {
		t.Log("background tab offscreen parking skipped: no distinct hidden CEF child HWND")
		return
	}
	restore, err := parkHiddenChildOffscreen(w.host, target, targetHWND)
	if err != nil {
		t.Logf("background tab offscreen parking refused: %v", err)
		return
	}
	defer func() {
		if err := restore(); err != nil {
			t.Errorf("restore hidden browser after offscreen witness: %v", err)
		}
	}()
	t.Log("background tab offscreen parking position=(20000,20000) shown_offscreen=true activation=false")
	time.Sleep(250 * time.Millisecond)
	pagePixels, screenshots = 0, 0
	for run := 1; run <= 5; run++ {
		shot, err := w.host.CaptureRenderer(w.ctx, target)
		if err != nil {
			t.Logf("background tab parked WGC run=%d error=%v", run, err)
			continue
		}
		img, err := png.Decode(bytes.NewReader(shot.PNG))
		if err != nil {
			t.Logf("background tab parked WGC run=%d decode_error=%v", run, err)
			continue
		}
		screenshots++
		pixel := colorAt(img, img.Bounds().Dx()-20, img.Bounds().Dy()-20)
		if pixel == "#228b22" {
			pagePixels++
		}
		t.Logf("background tab parked WGC run=%d size=%dx%d fixture_pixel=%s", run, img.Bounds().Dx(), img.Bounds().Dy(), pixel)
	}
	t.Logf("background tab parked WGC summary page_pixels=%d/5 screenshots=%d/5 visible_tab_unchanged=true", pagePixels, screenshots)
	pagePixels, screenshots = 0, 0
	for run := 1; run <= 5; run++ {
		pngBytes, windowVisible, hwnd, err := targetWitness.PrintHiddenWindowForWitness(w.ctx, target)
		if err != nil {
			t.Logf("background tab parked PrintWindow run=%d error=%v", run, err)
			continue
		}
		img, err := png.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			t.Logf("background tab parked PrintWindow run=%d decode_error=%v", run, err)
			continue
		}
		screenshots++
		pixel := colorAt(img, img.Bounds().Dx()-20, img.Bounds().Dy()-20)
		if pixel == "#228b22" {
			pagePixels++
		}
		t.Logf("background tab parked PrintWindow run=%d hwnd=0x%x size=%dx%d child_hwnd_visible=%t fixture_pixel=%s", run, hwnd, img.Bounds().Dx(), img.Bounds().Dy(), windowVisible, pixel)
	}
	t.Logf("background tab parked PrintWindow summary page_pixels=%d/5 screenshots=%d/5 visible_tab_unchanged=true", pagePixels, screenshots)
}

func parkHiddenChildOffscreen(host *cef.Host, handle cef.Handle, raw uint64) (func() error, error) {
	type point struct{ x, y int32 }
	user32 := windows.NewLazySystemDLL("user32.dll")
	getRect := user32.NewProc("GetWindowRect")
	getParent := user32.NewProc("GetParent")
	screenToClient := user32.NewProc("ScreenToClient")
	setPos := user32.NewProc("SetWindowPos")
	hwnd := uintptr(raw)
	parent, _, _ := getParent.Call(hwnd)
	if parent == 0 {
		return nil, fmt.Errorf("hidden browser has no native parent window")
	}
	var rect windows.Rect
	if ok, _, err := getRect.Call(hwnd, uintptr(unsafe.Pointer(&rect))); ok == 0 {
		return nil, fmt.Errorf("GetWindowRect failed: %w", err)
	}
	origin := point{x: rect.Left, y: rect.Top}
	if ok, _, err := screenToClient.Call(parent, uintptr(unsafe.Pointer(&origin))); ok == 0 {
		return nil, fmt.Errorf("ScreenToClient failed: %w", err)
	}
	width, height := int(rect.Right-rect.Left), int(rect.Bottom-rect.Top)
	move := func(x, y int) error {
		return host.Do(func() error {
			if ok, _, err := setPos.Call(hwnd, 0, uintptr(int32(x)), uintptr(int32(y)), uintptr(width), uintptr(height), 0x0004|0x0010); ok == 0 {
				return fmt.Errorf("SetWindowPos failed: %w", err)
			}
			return nil
		})
	}
	if err := move(20000, 20000); err != nil {
		return nil, err
	}
	restore := func() error {
		showErr := host.Show(handle, false)
		moveErr := move(int(origin.x), int(origin.y))
		return errors.Join(showErr, moveErr)
	}
	if err := host.Show(handle, true); err != nil {
		_ = restore()
		return nil, err
	}
	return restore, nil
}
