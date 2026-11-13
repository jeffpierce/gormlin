//go:build linux

package cef

import "errors"

var ErrHostShuttingDown = errors.New("cef: host is shutting down")

func (h *Host) dispatchAdmissionErrorLocked(duringShutdown, contentCommand bool) error {
	if h.shutdownAdmission && !duringShutdown {
		return ErrHostShuttingDown
	}
	if h.nativeCloseGate && contentCommand && !duringShutdown {
		return ErrHostShuttingDown
	}
	return nil
}

func (h *Host) beginShutdownAdmission() error {
	h.dispatchMu.Lock()
	defer h.dispatchMu.Unlock()
	if h.dispatchClosedLocked() {
		return ErrHostClosed
	}
	h.shutdownAdmission = true
	h.shutdownActive = true
	return nil
}

func (h *Host) reopenShutdownAdmission() {
	h.dispatchMu.Lock()
	h.shutdownActive = false
	h.shutdownAdmission = false
	h.nativeCloseGate = false
	h.dispatchMu.Unlock()
}

func (h *Host) beginNativeCloseAdmission() {
	h.dispatchMu.Lock()
	if !h.shutdownActive {
		h.nativeCloseGate = true
	}
	h.dispatchMu.Unlock()
}

func (h *Host) reopenNativeCloseAdmission() {
	h.dispatchMu.Lock()
	if h.nativeCloseGate && !h.shutdownActive {
		h.nativeCloseGate = false
		h.shutdownAdmission = false
	}
	h.dispatchMu.Unlock()
}

func (h *Host) nativeClosePending() bool {
	h.dispatchMu.Lock()
	pending := h.nativeCloseGate
	h.dispatchMu.Unlock()
	return pending
}

// setQuitAsking records that the shell's close waits on pages that may ask
// the person (true from the deferred close until it is accepted or cancelled).
func (h *Host) setQuitAsking(asking bool) {
	h.dispatchMu.Lock()
	h.nativeQuitAsking = asking
	h.dispatchMu.Unlock()
}

// WindowClosePending reports the reversible phase before the shell accepts
// Close: content drains and pages may ask the person. The logical session must
// survive these child closes.
func (h *Host) WindowClosePending() bool {
	h.dispatchMu.Lock()
	pending := h.nativeCloseGate || h.nativeQuitAsking
	h.dispatchMu.Unlock()
	return pending
}
