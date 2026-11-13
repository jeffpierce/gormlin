//go:build windows

package cef

func (h *Host) dispatchAdmissionErrorLocked(_, _ bool) error { return nil }

func (h *Host) refuseNativeCloseContent(Handle) error { return nil }

// WindowClosePending reports a quit waiting on the page tabs (page_close_windows.go).
func (h *Host) WindowClosePending() bool { return windowsQuitPending.Load() }
