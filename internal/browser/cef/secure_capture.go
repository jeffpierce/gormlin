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

// SecureCaptureIdentityShown reports whether handle's title, icon and address
// may be shown in the shell (securecapture.Gate.IdentityShown).
func (h *Host) SecureCaptureIdentityShown(handle Handle) bool {
	return h.secureCaptureGate().IdentityShown(int(handle))
}

// SecurePopupProtected, SecurePopupWithheld and SecureCaptureTopLevelConfirmed
// answer for a popup by its own window, named by native browser id, and for
// the top-level window that draws its dialogs (securecapture.Gate).
func (h *Host) SecurePopupProtected(browserID int) bool {
	return h.secureCaptureGate().PopupProtected(browserID)
}

func (h *Host) SecurePopupWithheld(browserID int) bool {
	return h.secureCaptureGate().PopupWithheld(browserID)
}

func (h *Host) SecureCaptureTopLevelConfirmed() bool {
	return h.secureCaptureGate().TopLevelConfirmed()
}

// ObserveSecureCapture gives h's gate one native read-back and returns whether
// the surface may be shown. It answers from memory.
func (h *Host) ObserveSecureCapture(o securecapture.Observation) bool {
	return h.secureCaptureGate().Observe(o).Show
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
	if h.ObserveSecureCapture(o) {
		return 1
	}
	return 0
}
