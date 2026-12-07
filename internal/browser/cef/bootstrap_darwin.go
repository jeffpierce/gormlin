//go:build darwin

package cef

/*
#cgo CFLAGS: -std=c11 -fblocks -DCEF_API_VERSION=CEF_API_VERSION_LAST
#cgo LDFLAGS: -framework Cocoa -framework QuartzCore -framework CoreGraphics -framework Carbon
#include <stdlib.h>
#include "shim.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"
)

// The pinned macosarm64 CEF headers live at third_party/cef154/include. The
// packaged framework is loaded dynamically from Gormlin.app/Contents/Frameworks.

// ErrEngineMissing is returned by Bootstrap when the CEF engine could not be
// located or loaded under the supplied release directory (shim_bootstrap
// returned rc <= -1000).
var ErrEngineMissing = errors.New("cef: engine missing or unusable under release directory")

// Bootstrap wraps shim_bootstrap and MUST be called as the very first
// statement of main(), before config or window construction. The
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
		return rc, fmt.Errorf("%w: release_dir=%q rc=%d native_error=%d (%#x)",
			ErrEngineMissing, releaseDir, rc, native, native)
	}
	return rc, nil
}

// IsHelperProcess reports whether this process is a CEF helper, using the
// same test shim_bootstrap applies (shim_core_darwin.c is_helper). The process
// gate asks it before any preflight so that no failure, early or late, can
// send a helper on into ordinary Gormlin startup.
func IsHelperProcess() bool { return C.shim_is_helper_process() != 0 }

// chromiumSwitch runs the shim's own Chromium-equivalent switch reader
// (shim_core_darwin.c shim_chromium_switch) over argv, argv[0] being the
// program: the value Chromium would see for name, and how many times it
// occurs. It exists so switches_darwin_test.go can pin that reader.
func chromiumSwitch(argv []string, name string) (string, int) {
	cargs, release := cArgv(argv)
	defer release()
	cname := C.CString(name)
	defer C.free(unsafe.Pointer(cname))
	out := (*C.char)(C.calloc(4096, 1))
	defer C.free(unsafe.Pointer(out))
	n := C.shim_chromium_switch(C.int(len(argv)), &cargs[0], cname, out, 4096)
	return C.GoString(out), int(n)
}

// helperArgv runs the shim's own helper classifier (shim_helper_argv, which
// is_helper and the Go gate both use) over argv. For switches_darwin_test.go.
func helperArgv(argv []string) bool {
	cargs, release := cArgv(argv)
	defer release()
	return C.shim_helper_argv(C.int(len(argv)), &cargs[0]) != 0
}

// cArgv copies argv into a NULL-terminated C array; release frees it.
func cArgv(argv []string) ([]*C.char, func()) {
	cargs := make([]*C.char, len(argv)+1)
	for i, arg := range argv {
		cargs[i] = C.CString(arg)
	}
	return cargs, func() {
		for _, p := range cargs {
			if p != nil {
				C.free(unsafe.Pointer(p))
			}
		}
	}
}
