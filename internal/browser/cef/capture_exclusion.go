//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
extern int shim_capture_exclusion_set(int on, unsigned int* readback, unsigned int* native_error);
*/
import "C"

import (
	"fmt"
	"runtime"
)

// Capture exclusion states, as receipts name them.
const (
	CaptureExcluded    = "excluded"
	CaptureIncluded    = "included"
	CaptureUnsupported = "unsupported"
	// CaptureKeptForSecure: sharing again was asked while a secure tab's
	// content was still visible, so the window stays excluded (Windows).
	CaptureKeptForSecure = "kept_excluded_secure_content_visible"
)

// SetCaptureExclusion excludes the top-level window from screen capture (on)
// or shares it again: Windows display affinity WDA_EXCLUDEFROMCAPTURE/WDA_NONE,
// macOS NSWindowSharingNone/ReadOnly. Linux reports CaptureUnsupported. The
// readback is what the OS reports after the change. Turning it on here is not
// what protects a secure page: the native show gate applies and reads the
// exclusion back before any secure content is shown (shim_secure_capture.h).
func (h *Host) SetCaptureExclusion(on bool) (state string, readback uint32, err error) {
	var rc C.int
	var back, nativeErr C.uint
	err = h.Do(func() error {
		flag := C.int(0)
		if on {
			flag = 1
		}
		rc = C.shim_capture_exclusion_set(flag, &back, &nativeErr)
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	switch {
	case rc < 0:
		return CaptureUnsupported, 0, nil
	case rc == 2:
		return CaptureKeptForSecure, uint32(back), nil
	case rc == 0:
		return "", uint32(back), fmt.Errorf("cef: capture exclusion %t not applied on %s: native_error=%d",
			on, runtime.GOOS, uint32(nativeErr))
	case on:
		return CaptureExcluded, uint32(back), nil
	}
	return CaptureIncluded, uint32(back), nil
}
