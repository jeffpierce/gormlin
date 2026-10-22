//go:build windows

package main

import (
	"context"
	"fmt"
	"time"
)

func awaitShell(ctx context.Context, done <-chan struct{}, pid uint32, timeout time.Duration) (uintptr, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		hwnd, err := findShell(pid)
		if err != nil {
			return 0, err
		}
		if hwnd != 0 {
			return hwnd, nil
		}
		if !waitFor(ctx, done, 100*time.Millisecond) {
			return 0, fmt.Errorf("child exited or deadline reached before shell discovery; context=%v", ctx.Err())
		}
	}
	return 0, fmt.Errorf("no GormlinShellWnd for exact PID %d within %s", pid, timeout)
}

func perform(ctx context.Context, done <-chan struct{}, r *recorder, hwnd uintptr, name string, command uintptr, iconic, zoomed bool) bool {
	start := time.Now()
	err := post(hwnd, 0x0112, command) // WM_SYSCOMMAND; accepted != processed.
	r.emit(name+"_post", map[string]any{"command": command, "accepted": err == nil, "error": errorText(err)})
	if err != nil {
		return false
	}
	if !waitFor(ctx, done, 700*time.Millisecond) {
		r.emit(name+"_interrupted", errorText(ctx.Err()))
		return false
	}
	s := inspect(hwnd, true)
	// Windows reports IsZoomed false when minimized; do not assume restoration
	// or maximize from posting success. These are independent state readbacks.
	matched := s.Exists && s.Iconic == iconic && s.Zoomed == zoomed
	r.emit(name+"_readback", map[string]any{"state": s, "requested_state_observed": matched, "elapsed_ms": time.Since(start).Milliseconds()})
	geometryOK := true
	if !iconic {
		geometryOK = geometryReceipt(r, hwnd, name, s)
	}
	return matched && geometryOK && len(s.GeometryErrors) == 0 && s.NullProbe.Delivered
}

func closeAndObserve(ctx context.Context, done <-chan struct{}, r *recorder, hwnd uintptr) bool {
	start := time.Now()
	err := post(hwnd, 0x0010, 0) // WM_CLOSE, never forced process termination.
	r.emit("close_post", map[string]any{"accepted": err == nil, "error": errorText(err)})
	if err != nil {
		return false
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	disappeared := false
	observeWindow := func() {
		if !disappeared && !truth(isWindow, hwnd) {
			disappeared = true
			r.emit("window_disappeared", map[string]any{"hwnd": fmt.Sprintf("0x%x", hwnd), "elapsed_ms": time.Since(start).Milliseconds()})
		}
	}
	for {
		observeWindow()
		select {
		case <-done:
			observeWindow()
			r.emit("close_process_exit_observed", map[string]any{"elapsed_ms": time.Since(start).Milliseconds(), "window_disappeared": disappeared})
			return disappeared
		case <-ctx.Done():
			r.emit("close_deadline", ctx.Err().Error())
			return false
		case <-deadline.C:
			r.emit("close_5s_timeout", map[string]any{"window_disappeared": disappeared, "state": inspect(hwnd, false)})
			return false
		case <-ticker.C:
		}
	}
}
