//go:build windows

package cef

// proccheck_windows.go -- Windows-native, observation-only CEF child check.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cefChildSettleWindow = 2 * time.Second
	cefChildSettleTick   = 50 * time.Millisecond
	maxProcessImagePath  = 32 * 1024
)

// countCEFChildProcesses observes direct children of pid whose full executable
// identity matches this process. It does not terminate, signal, or otherwise
// modify any process. Query failures are returned so callers can report the
// result as failed rather than silently treating it as zero.
func countCEFChildProcesses(ctx context.Context, pid uint32) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	expected, err := os.Executable()
	if err != nil {
		return 0, fmt.Errorf("cef: resolve host executable: %w", err)
	}
	expected = normalizeExecutableIdentity(expected)

	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, fmt.Errorf("cef: create process snapshot: %w", err)
	}
	defer windows.CloseHandle(snapshot)

	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return 0, fmt.Errorf("cef: read first process entry: %w", err)
	}

	count := 0
	for {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		// A reused parent PID can make an unrelated process look like our child.
		// Its snapshot image name is enough to exclude it before opening a
		// possibly protected system process for the full-path check.
		if entry.ParentProcessID == pid && strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), filepath.Base(expected)) {
			image, err := processImageIdentity(entry.ProcessID)
			if err != nil {
				if !errors.Is(err, windows.ERROR_INVALID_PARAMETER) && !errors.Is(err, windows.ERROR_NOT_FOUND) && !errors.Is(err, errChildExited) {
					return count, fmt.Errorf("cef: query child pid %d image: %w", entry.ProcessID, err)
				}
				// It exited between the snapshot and OpenProcess, or between
				// OpenProcess and the image query: gone, not a failed check.
			} else if normalizeExecutableIdentity(image) == expected {
				count++
			}
		}

		if err := windows.Process32Next(snapshot, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return count, nil
			}
			return count, fmt.Errorf("cef: read next process entry: %w", err)
		}
	}
}

// waitForCEFChildProcesses gives children a short, context-bounded window to
// exit after the host has been asked to shut down. This is diagnostic settling,
// not a guarantee that a crashed host cannot leave an orphan behind.
func waitForCEFChildProcesses(ctx context.Context, pid uint32) (int, error) {
	settleCtx, cancel := context.WithTimeout(ctx, cefChildSettleWindow)
	defer cancel()

	for {
		count, err := countCEFChildProcesses(settleCtx, pid)
		if err != nil && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return count, err
		}
		if err == nil && count == 0 {
			return 0, nil
		}

		timer := time.NewTimer(cefChildSettleTick)
		select {
		case <-settleCtx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			if err != nil {
				return count, fmt.Errorf("cef: child image still inaccessible after settling window: %w", err)
			}
			return count, fmt.Errorf("cef: child settling window ended: %w", settleCtx.Err())
		case <-timer.C:
		}
	}
}

// errChildExited marks a child that exited while its process object was still
// open: QueryFullProcessImageName then fails with ERROR_GEN_FAILURE ("A device
// attached to the system is not functioning") and GetExitCodeProcess no longer
// reads STILL_ACTIVE.
var errChildExited = errors.New("child exited during the image query")

const stillActive = 259 // STILL_ACTIVE

func processImageIdentity(pid uint32) (string, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", fmt.Errorf("open process: %w", err)
	}
	defer windows.CloseHandle(handle)

	path := make([]uint16, maxProcessImagePath)
	size := uint32(len(path))
	if err := windows.QueryFullProcessImageName(handle, 0, &path[0], &size); err != nil {
		var code uint32
		if windows.GetExitCodeProcess(handle, &code) == nil && code != stillActive {
			return "", fmt.Errorf("%w (exit code %d): %w", errChildExited, code, err)
		}
		return "", err
	}
	return windows.UTF16ToString(path[:size]), nil
}

func normalizeExecutableIdentity(path string) string {
	path = filepath.Clean(path)
	path = strings.TrimPrefix(path, `\\?\`)
	return strings.ToLower(path)
}
