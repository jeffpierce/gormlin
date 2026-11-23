//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// ownerProcessImage names the executable of a live process, for deciding
// whether a pid still looks like a Gormlin before the person is offered the
// button that ends it. ok is false when the process is gone or unreadable.
func ownerProcessImage(pid uint32) (image string, ok bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(handle)
	buffer := make([]uint16, windows.MAX_PATH*4)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil {
		return "", false
	}
	return filepath.Base(windows.UTF16ToString(buffer[:size])), true
}

// endOwnerProcess terminates the process and waits briefly for it to be gone.
// It is only called after the person pressed the explicit end button.
func endOwnerProcess(pid uint32) error {
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return fmt.Errorf("open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(handle)
	if err := windows.TerminateProcess(handle, 1); err != nil {
		return fmt.Errorf("terminate process %d: %w", pid, err)
	}
	if event, err := windows.WaitForSingleObject(handle, 5000); err != nil || event != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("process %d did not exit after terminate (wait result %d, error %v)", pid, event, err)
	}
	return nil
}

// looksLikeGormlin is the identity check on an image name.
func looksLikeGormlin(image string) bool {
	return strings.Contains(strings.ToLower(image), "gormlin")
}
