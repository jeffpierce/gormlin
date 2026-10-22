//go:build linux

package cef

/*
#cgo CFLAGS: -std=c11 -D_GNU_SOURCE -DCEF_API_VERSION=CEF_API_VERSION_LAST
#cgo LDFLAGS: -ldl
#include "shim.h"
const char* shim_loader_error_detail(void);
*/
import "C"

import (
	"errors"
	"fmt"
	"runtime"
)

// Linux loads the pinned CEF shared library from the supplied release directory.

// ErrEngineMissing is returned by Bootstrap when the CEF engine could not be
// located or loaded under the supplied release directory (shim_bootstrap
// returned rc <= -1000).
var ErrEngineMissing = errors.New("cef: engine missing or unusable under release directory")

// BootstrapError keeps the loader's immediate dlerror alongside the native
// return code so launch diagnostics retain the actual dlopen/dlsym cause.
type BootstrapError struct {
	ReleaseDir string
	Result     int
	NativeCode uint32
	Loader     string
}

func (e *BootstrapError) Error() string {
	message := fmt.Sprintf("%v: release_dir=%q rc=%d native_error=%d (%#x)",
		ErrEngineMissing, e.ReleaseDir, e.Result, e.NativeCode, e.NativeCode)
	if e.Loader != "" {
		message += fmt.Sprintf(" loader=%q", e.Loader)
	}
	return message
}

func (e *BootstrapError) Unwrap() error { return ErrEngineMissing }

// Bootstrap wraps shim_bootstrap and MUST be called as the very first
// statement of main(), before config, ledger, or window construction. The
// separately packaged Gormlin Helper process re-executes this Go entrypoint;
// its CEF process work must finish before any ordinary Gormlin startup.
//
// Return contract:
//   - rc >= 0: this process IS a CEF subprocess that has already finished.
//     The caller must call os.Exit(rc) immediately and unconditionally.
//     Bootstrap returns (rc, nil) for this case -- rc is not an error, it is
//     the subprocess's real exit code, including 0 for a clean exit.
//   - rc == -1: this is the browser (main) process; continue starting
//     Gormlin normally. Bootstrap returns (-1, nil).
//   - rc <= -1000: the framework could not be bootstrapped. Bootstrap returns
//     (rc, error) wrapping ErrEngineMissing and the captured native code.
func Bootstrap(releaseDir string) (int, error) {
	dir := utf16Units(releaseDir)
	rc := int(C.shim_bootstrap(u16ptr(dir), C.int(len(dir))))
	runtime.KeepAlive(dir)
	if rc <= -1000 {
		native := uint32(C.shim_last_error())
		return rc, &BootstrapError{ReleaseDir: releaseDir, Result: rc,
			NativeCode: native, Loader: C.GoString(C.shim_loader_error_detail())}
	}
	return rc, nil
}
