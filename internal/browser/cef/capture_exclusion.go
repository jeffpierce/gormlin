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

	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
)

// Capture exclusion states, as receipts name them.
const (
	CaptureExcluded    = "excluded"
	CaptureIncluded    = "included"
	CaptureUnsupported = "unsupported"
	// CaptureKeptForSecure: sharing again was asked while a secure tab's
	// content was still visible, so the window stays excluded (Windows).
	CaptureKeptForSecure = "kept_excluded_secure_content_visible"
	CaptureKeptForText   = "kept_until_secure_text_off_screen"
)

// ReleaseCaptureExclusion releases the top-level window on the UI thread once
// both the shell text and the native page are off screen. It invalidates the
// prior protection proof before another state can use it.
func (h *Host) ReleaseCaptureExclusion(text *securecapture.TextAck) (state string, readback uint32, err error) {
	var rc C.int
	var back, nativeErr C.uint
	var keptForText bool
	err = h.Do(func() error {
		keptForText = !text.Release(func() {
			rc = C.shim_capture_exclusion_set(0, &back, &nativeErr)
			if rc != 2 {
				h.secureCaptureGate().Released()
			}
		})
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	switch {
	case keptForText:
		return CaptureKeptForText, 0, nil
	case rc < 0:
		return CaptureUnsupported, 0, nil
	case rc == 2:
		return CaptureKeptForSecure, uint32(back), nil
	case rc == 0:
		return "", uint32(back), fmt.Errorf("cef: capture exclusion release failed on %s: native_error=%d",
			runtime.GOOS, uint32(nativeErr))
	}
	return CaptureIncluded, uint32(back), nil
}
