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
	byID := make(map[string]computeruse.Element, len(response.Elements))
	children := make(map[string][]string, len(response.Elements))
	documentRoots := make([]string, 0, 2)
	for _, element := range response.Elements {
		byID[element.ID] = element
		if element.ParentID != "" {
			children[element.ParentID] = append(children[element.ParentID], element.ID)
		}
		if element.Role == "document" {
			documentRoots = append(documentRoots, element.ID)
		}
	}
	if len(documentRoots) == 0 {
		return nil, fmt.Errorf("platform accessibility tree has no document root")
	}
	rootID, rootSize := "", -1
	for _, candidate := range documentRoots {
		queue, visited := []string{candidate}, map[string]bool{}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if visited[id] {
				continue
			}
			visited[id] = true
			queue = append(queue, children[id]...)
		}
		if len(visited) > rootSize {
			rootID, rootSize = candidate, len(visited)
		}
	}
	pageIDs := map[string]bool{}
	queue := []string{rootID}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if pageIDs[id] {
			continue
		}
		pageIDs[id] = true
		queue = append(queue, children[id]...)
	}
	page := make([]computeruse.Element, 0, len(pageIDs))
	for _, element := range response.Elements {
		if !pageIDs[element.ID] {
			continue
		}
		if element.ID == rootID {
			element.ParentID = ""
		}
		page = append(page, element)
	}
	return page, nil
}
