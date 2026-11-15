//go:build darwin

package cef

func (h *Host) dispatchAdmissionErrorLocked(during, _ bool) error {
	return h.lifecycleAdmissionError(during)
}

func (h *Host) refuseNativeCloseContent(Handle) error { return nil }

func (h *Host) WindowClosePending() bool { return false }
