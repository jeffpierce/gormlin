//go:build windows

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/computeruse"
	"golang.org/x/sys/windows"
)

func nativeAXTarget(ctx context.Context, h *Host, handle Handle) (platformAXTarget, error) {
	var hwnd uintptr
	if err := h.DoContext(ctx, func() error {
		var target C.shim_capture_target_t
		if C.shim_capture_target(C.int(handle), &target) == 0 {
			return fmt.Errorf("CEF windowed browser target unavailable")
		}
		hwnd = uintptr(target.view)
		return nil
	}); err != nil {
		return platformAXTarget{}, err
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid); err != nil {
		return platformAXTarget{}, fmt.Errorf("native accessibility target process unavailable: %w", err)
	}
	if pid == 0 {
		return platformAXTarget{}, fmt.Errorf("native accessibility target has no process id")
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return platformAXTarget{}, fmt.Errorf("native accessibility process identity unavailable: %w", err)
	}
	defer windows.CloseHandle(process)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user); err != nil {
		return platformAXTarget{}, fmt.Errorf("native accessibility process lifetime unavailable: %w", err)
	}
	start := uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	if start == 0 {
		return platformAXTarget{}, fmt.Errorf("native accessibility process lifetime is empty")
	}
	return platformAXTarget{windowID: fmt.Sprintf("%d:%d:%016x", hwnd, pid, start)}, nil
}

func nativeAXSource() string { return "windows_uia" }

func selectPlatformAX(response computeruse.Response, _ platformAXTarget) ([]computeruse.Element, error) {
	// The Windows helper scopes each observation before deciding readiness.
	return response.Elements, nil
}
