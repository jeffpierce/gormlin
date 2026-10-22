//go:build windows

package shell

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type cefAttachment struct {
	host                *cef.Host
	handle              cef.Handle
	shell               *Shell
	shellHandle         cef.Handle
	shellURL            string
	contentVisible      atomic.Bool
	pageState           cefPageState
	focusMu             sync.Mutex
	pendingInitialFocus bool
}

var (
	attachMu   sync.Mutex
	attachment *cefAttachment
)

// HWND is a readback identity for the CEF-owned top-level window.
func (s *Shell) HWND() uintptr { return uintptr(s.hwnd) }

// SetBrowserBounds converts the physical stage rectangle to CEF Views DIPs
// using the live top-level DPI. CEF owns positioning and visibility.
func (s *Shell) SetBrowserBounds(r cef.Rect, visible bool) error {
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil {
		// The first StageRect may race CEF attachment. Its later state update
		// supplies the authoritative geometry when the view exists.
		slog.Debug("shell.cef.bounds_dropped", seam.LogKeyModule,
			string(seam.ModuleShell), "reason", "browser_view_not_attached")
		return nil
	}
	if a.shell != s || a.handle == 0 {
		return fmt.Errorf("shell: CEF Browser view is not attached")
	}
	if !visible && (r.W <= 0 || r.H <= 0) {
		if err := a.host.Show(a.handle, false); err != nil {
			return err
		}
		a.contentVisible.Store(false)
		return nil
	}
	if r.W <= 0 || r.H <= 0 {
		return fmt.Errorf("shell: visible Browser view requires positive bounds")
	}
	dpi := float64(dpiForWindow(s.hwnd))
	toDIP := func(n int32) int32 { return int32(math.Round(float64(n) * 96 / dpi)) }
	viewRect := cef.Rect{X: toDIP(r.X), Y: toDIP(r.Y), W: toDIP(r.W), H: toDIP(r.H)}
	if viewRect.W < 1 {
		viewRect.W = 1
	}
	if viewRect.H < 1 {
		viewRect.H = 1
	}
	s.logCEFWindowReadback(a, "before_bounds")
	if err := a.host.SetBounds(a.handle, viewRect); err != nil {
		return fmt.Errorf("shell: CEF Browser view bounds: %w", err)
	}
	s.logCEFWindowReadback(a, "after_bounds")
	if err := a.host.Show(a.handle, visible); err != nil {
		return fmt.Errorf("shell: CEF Browser view visibility: %w", err)
	}
	a.contentVisible.Store(visible)
	s.logCEFWindowReadback(a, "after_show")
	s.logReceipt("shell.cef.bounds", "device_x", r.X, "device_y", r.Y,
		"device_w", r.W, "device_h", r.H, "view_x", viewRect.X, "view_y", viewRect.Y,
		"view_w", viewRect.W, "view_h", viewRect.H, "visible", visible)
	return nil
}

func (s *Shell) logCEFWindowReadback(a *cefAttachment, phase string) {
	rb, err := a.host.WindowReadback(a.handle)
	if err != nil {
		s.logReceipt("shell.cef.views.readback", "phase", phase, "error", err.Error())
		return
	}
	s.logReceipt("shell.cef.views.readback", "phase", phase,
		"hwnd", fmt.Sprintf("0x%X", rb.HWND),
		"cef_window", fmt.Sprintf("0x%X", uintptr(s.hwnd)),
		"rect", fmt.Sprintf("%d,%d %dx%d", rb.X, rb.Y, rb.Width, rb.Height),
		"visible", rb.Visible)
}

func (s *Shell) BrowserChild() (*cef.Host, cef.Handle, bool) {
	attachMu.Lock()
	defer attachMu.Unlock()
	if attachment == nil || attachment.shell != s || attachment.handle == 0 {
		return nil, 0, false
	}
	return attachment.host, attachment.handle, true
}

// ShutdownCEFChild closes both CEF views and the host. A repeated call is safe.
func (s *Shell) ShutdownCEFChild(ctx context.Context) error {
	s.RetireCEFPageChannel()
	attachMu.Lock()
	a := attachment
	if a != nil && a.shell == s {
		attachment = nil
	} else {
		a = nil
	}
	attachMu.Unlock()
	if a == nil {
		return nil
	}
	return a.host.Shutdown(ctx)
}
