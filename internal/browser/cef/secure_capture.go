//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"runtime"
	"sync"

	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
)

// secureCaptureGates keeps the gate of the process's Host. There is one Host
// per process; keying it by host keeps a test's fresh Host from inheriting an
// earlier one's state.
var secureCaptureGates struct {
	mu       sync.Mutex
	host     *Host
	gate     *securecapture.Gate
	observer func(securecapture.Change)
}

// SetSecureCaptureObserver installs fn to hear each securecapture.Change. It
// is called on the UI thread and must not block or take the caller's locks:
// hand it off. A change is a nudge; SecureCaptureWithheld is the state to read.
func (h *Host) SetSecureCaptureObserver(fn func(securecapture.Change)) {
	secureCaptureGates.mu.Lock()
	defer secureCaptureGates.mu.Unlock()
	secureCaptureGates.observer = fn
}

func notifySecureCapture(c securecapture.Change) {
	secureCaptureGates.mu.Lock()
	fn := secureCaptureGates.observer
	secureCaptureGates.mu.Unlock()
	if fn != nil {
		fn(c)
	}
}

// secureCaptureGate is h's gate.
func (h *Host) secureCaptureGate() *securecapture.Gate {
	secureCaptureGates.mu.Lock()
	defer secureCaptureGates.mu.Unlock()
	if secureCaptureGates.host != h || secureCaptureGates.gate == nil {
		secureCaptureGates.host = h
		secureCaptureGates.gate = securecapture.NewGate(runtime.GOOS, h.log, notifySecureCapture)
	}
	return secureCaptureGates.gate
}

// SecureCaptureWithheld reports whether handle's secure content is withheld
// because its window could not be protected from screen capture.
func (h *Host) SecureCaptureWithheld(handle Handle) bool {
	return h.secureCaptureGate().Withheld(int(handle))
}

// SecureCaptureConfirmed reports whether handle's page text may be put on
// screen: on Windows only after its show read the exclusion back as on
// (securecapture.Gate.Confirmed).
func (h *Host) SecureCaptureConfirmed(handle Handle) bool {
	return h.secureCaptureGate().Confirmed(int(handle))
}

// SecureCaptureReleased records that the top-level window's exclusion was
// turned off, so no tab's protection is proven until its next show.
func (h *Host) SecureCaptureReleased() {
	h.secureCaptureGate().Released()
}

// ForgetSecureCapture drops the gate's memory of a closed tab.
func (h *Host) ForgetSecureCapture(handle Handle) {
	h.secureCaptureGate().Forget(int(handle))
}

// goCefSecureCaptureDecide is the native gate's question, asked on the UI
// thread right before a secure surface would be shown, after its exclusion
// was applied and read back (shim_secure_capture.h). 1: show it. It answers
// from memory. With no host to receipt the decision or tell the operator, a
// gated platform (Windows) withholds the surface (fail closed), as the secure
// navigation gate refuses; macOS shows it, as it did before.
//
//export goCefSecureCaptureDecide
func goCefSecureCaptureDecide(handle, browserID, surface, window, applied C.int, readback, nativeError C.uint) C.int {
	o := securecapture.Observation{
		Surface: securecapture.Surface(surface), Handle: int(handle), BrowserID: int(browserID),
		WindowFound: window != 0, Applied: applied != 0, Readback: uint32(readback), NativeError: uint32(nativeError),
	}
	h := getActiveHost()
	if h == nil {
		if securecapture.Gated(runtime.GOOS) {
			return 0
		}
		return 1
	}
	if h.secureCaptureGate().Observe(o).Show {
		return 1
	}
	return 0
}

// goCefSecureDevToolsRefused is the native command hook's report that a secure
// page's DevTools was not opened (securecapture.DevToolsOpens): handle is the
// secure tab, or the tab that opened the secure popup. With no host the
// command is still refused; nothing else can be told.
//
//export goCefSecureDevToolsRefused
func goCefSecureDevToolsRefused(handle, browserID, command C.int) {
	if h := getActiveHost(); h != nil {
		h.secureCaptureGate().DevToolsNotOpened(int(handle), int(browserID), int(command))
	}
}
