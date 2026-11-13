//go:build windows

package cef

/*
#cgo windows LDFLAGS: -lshell32
#include "shim_child_process_windows.h"
*/
import "C"

import (
	"fmt"
	"log/slog"
	"sync"
)

// Receipts about the CEF child processes, which on Windows are this same
// executable started again with --type=<role> (shim_child_launch_windows.c
// reports launches; shim_child_crash_windows.c writes, inside each child, the
// site of a deliberate crash into cef.log).

const gpuProcessType = "gpu-process"

// childLaunches counts launches per child type for the whole process: there
// is one CEF context, so one GPU process at a time and one count.
var childLaunches = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

func countChildLaunch(processType string) int {
	childLaunches.Lock()
	defer childLaunches.Unlock()
	childLaunches.n[processType]++
	return childLaunches.n[processType]
}

//export goCefChildLaunch
func goCefChildLaunch(kind *C.ushort, kindLen, flags C.int, useGL *C.ushort, useGLLen C.int,
	useANGLE *C.ushort, useANGLELen C.int) {
	processType := decodeUTF16(kind, kindLen)
	launch := countChildLaunch(processType)
	log := slog.Default()
	if h := getActiveHost(); h != nil {
		log = h.log
	}
	attrs := []any{"module", moduleBrowser, "process_type", processType, "launch", launch,
		"disable_gpu", flags&1 != 0, "disable_gpu_compositing", flags&2 != 0,
		"use_gl", decodeUTF16(useGL, useGLLen), "use_angle", decodeUTF16(useANGLE, useANGLELen)}
	switch {
	case processType != gpuProcessType:
		log.Debug("cef.child_process.launch", attrs...)
	case launch == 1:
		log.Info("cef.gpu_process.launch", append(attrs, "receipt", true)...)
	default:
		// Chromium starts a GPU process again only after the previous one
		// ended. cef.log holds its exit code ("GPU process exited
		// unexpectedly") and, for a deliberate crash, the gormlin_child_crash
		// line naming the site that raised it.
		log.Warn("cef.gpu_process.relaunch", append(attrs, "receipt", true,
			"cause", "previous_gpu_process_ended", "cause_detail", "cef.log",
			"effect", "the GPU work of every page starts over in the new process; after three ends Chromium turns hardware acceleration off for the rest of the session")...)
	}
}

func windowsVersion(which C.int) (string, bool) {
	var major, minor, build C.uint
	if C.shim_windows_version(which, &major, &minor, &build) == 0 {
		return "unknown", false
	}
	return fmt.Sprintf("%d.%d.%d", uint(major), uint(minor), uint(build)), true
}

// logEngineWindowsVersion records the Windows version the browser engine is
// told next to the system's own. Chromium reads it with GetVersionEx, which
// Windows answers from the executable's compatibility manifest; every CEF
// process here is this executable, so a mismatch applies to the browser, GPU
// and renderer processes alike.
func logEngineWindowsVersion(log *slog.Logger) {
	seen, seenOK := windowsVersion(0)
	actual, actualOK := windowsVersion(1)
	attrs := []any{"module", moduleBrowser, "receipt", true,
		"windows_version_seen_by_engine", seen, "windows_version", actual}
	switch {
	case !seenOK || !actualOK:
		log.Warn("cef.host.windows_version", append(attrs, "cause", "version_query_failed",
			"effect", "which Windows version the browser engine works from is not known")...)
	case seen != actual:
		log.Warn("cef.host.windows_version", append(attrs,
			"cause", "executable_not_declared_for_this_windows_version",
			"effect", "the browser engine in every Gormlin process works from an older Windows version than the system's and takes the code paths it keeps for that version")...)
	default:
		log.Info("cef.host.windows_version", attrs...)
	}
}
