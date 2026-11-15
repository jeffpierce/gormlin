//go:build windows

package cef

func (h *Host) dispatchAdmissionErrorLocked(during, _ bool) error {
	return h.lifecycleAdmissionError(during)
}

func (h *Host) refuseNativeCloseContent(Handle) error { return nil }

// WindowClosePending reports a quit waiting on the page tabs (page_close_windows.go).
func (h *Host) WindowClosePending() bool { return windowsQuitPending.Load() }
