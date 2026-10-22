//go:build windows

package cef

/*
#cgo CFLAGS: -DCEF_API_VERSION=CEF_API_VERSION_LAST
#cgo LDFLAGS: -lcomctl32
#include "shim.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"runtime"
)

// The CFLAGS path above resolves to <repo root>/third_party/cef154 (${SRCDIR} is
// internal/browser/cef; three ".." components reach the repo root), which is
// where cef-build's tools/fetch-cef.ps1 extracts the CEF include/ + Release/
// tree. The shim's .c files include CEF's own capi headers from under it, so
// the tree must exist before this package builds -- tools/build.ps1 fetches
// it when absent (build-cgo.ps1 Resolve-CgoBuildInputs).
//
// JOIN RECONCILIATION (w5b-join-browser): this file was authored by cef-host
// against a stand-in header (cef_host_standin.h, now deleted) that took
// UTF-8 strings and returned an error STRING from shim_last_error. The
// landed shim.h takes UTF-16 buffers with explicit lengths and returns the
// captured Win32 error CODE (unsigned int) from shim_last_error. The calls
// below follow the landed shim; utf16_windows.go holds the shared helpers.

// ErrEngineMissing is returned by Bootstrap when the CEF engine could not be
// located or loaded under the supplied release directory (shim_bootstrap
// returned rc <= -1000). The caller (cmd/gormlin's RunCEFGateOrExit,
// cef-main-gate task ordinal 10) must NOT exit the process for this error:
// D4/D5 (sibling liveness) require the app to keep running without a
// browser -- chat and non-browser tools still work.
var ErrEngineMissing = errors.New("cef: engine missing or unusable under release directory")

// Bootstrap wraps shim_bootstrap and MUST be called as the very first
// statement of main(), before any flag parsing, config load, ledger open,
// or shell/window construction (D4). The reason is not cosmetic: CEF's
// renderer, GPU, and utility subprocesses are this same gormlin.exe
// re-executed with a --type= switch, and shim_bootstrap's job (via
// cef_execute_process) is to detect that case, run the subprocess to
// completion, and return its exit code before ANYTHING else in this
// process has touched shared state (config files, the SQLite ledger, or a
// second top-level window) that a short-lived subprocess must never see or
// mutate.
//
// Return contract:
//   - rc >= 0: this process IS a CEF subprocess that has already finished.
//     The caller must call os.Exit(rc) immediately and unconditionally.
//     Bootstrap returns (rc, nil) for this case -- rc is not an error, it is
//     the subprocess's real exit code, including 0 for a clean exit.
//   - rc == -1: this is the browser (main) process; continue starting
//     Gormlin normally. Bootstrap returns (-1, nil).
//   - rc <= -1000: the engine could not be bootstrapped (libcef.dll absent,
//     wrong architecture, etc.). Bootstrap returns (rc, error) with error
//     wrapping ErrEngineMissing and shim_last_error()'s Win32 code. The
//     caller does NOT exit; it logs and continues without a browser.
func Bootstrap(releaseDir string) (int, error) {
	dir := utf16Units(releaseDir)
	rc := int(C.shim_bootstrap(u16ptr(dir), C.int(len(dir))))
	runtime.KeepAlive(dir)
	if rc <= -1000 {
		win32 := uint32(C.shim_last_error())
		return rc, fmt.Errorf("%w: release_dir=%q rc=%d win32_error=%d (%#x)",
			ErrEngineMissing, releaseDir, rc, win32, win32)
	}
	return rc, nil
}
