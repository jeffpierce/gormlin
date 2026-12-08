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

// EventSecureCapture is a secure surface withheld because its window could
// not be protected from screen capture, or shown again once it could
// (securecapture.Change). Go-only: never a SHIM_EV code.
const EventSecureCapture EventKind = 65

// secureCaptureGates keeps the gate of the process's Host. There is one Host
// per process; keying it by host keeps a test's fresh Host from inheriting an
// earlier one's state.
var secureCaptureGates struct {
	mu   sync.Mutex
	host *Host
	gate *securecapture.Gate
}

// secureCaptureGate is h's gate. Its changes reach the event consumer as
// EventSecureCapture on the tab they are about.
func (h *Host) secureCaptureGate() *securecapture.Gate {
	secureCaptureGates.mu.Lock()
	defer secureCaptureGates.mu.Unlock()
	if secureCaptureGates.host != h || secureCaptureGates.gate == nil {
		secureCaptureGates.host = h
		secureCaptureGates.gate = securecapture.NewGate(runtime.GOOS, h.log, func(c securecapture.Change) {
			h.dispatchEvent(Event{Handle: Handle(c.Handle), Kind: EventSecureCapture, SecureCapture: c})
		})
	}
	return secureCaptureGates.gate
}

// SecureCaptureWithheld reports whether handle's secure content is withheld
// because its window could not be protected from screen capture.
func (h *Host) SecureCaptureWithheld(handle Handle) bool {
	return h.secureCaptureGate().Withheld(int(handle))
}

// ForgetSecureCapture drops the gate's memory of a closed tab.
func (h *Host) ForgetSecureCapture(handle Handle) {
	h.secureCaptureGate().Forget(int(handle))
}

// goCefSecureCaptureDecide is the native gate's question, asked on the UI
// thread right before a secure surface would be shown, after its exclusion
// was applied and read back (shim_secure_capture.h). 1: show it. It answers
// from memory. With no host to receipt the decision or tell the operator, the
// surface is withheld (fail closed), as the secure navigation gate refuses.
//
//export goCefSecureCaptureDecide
func goCefSecureCaptureDecide(handle, browserID, surface, window, applied C.int, readback, nativeError C.uint) C.int {
	o := securecapture.Observation{
		Surface: securecapture.Surface(surface), Handle: int(handle), BrowserID: int(browserID),
		WindowFound: window != 0, Applied: applied != 0, Readback: uint32(readback), NativeError: uint32(nativeError),
	}
	h := getActiveHost()
	if h == nil {
		return 0
	}
	if h.secureCaptureGate().Observe(o).Show {
		return 1
	}
	return 0
}
