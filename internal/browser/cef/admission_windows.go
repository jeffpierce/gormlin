//go:build windows

package cef

func (h *Host) dispatchAdmissionErrorLocked(_, _ bool) error { return nil }

func (h *Host) refuseNativeCloseContent(Handle) error { return nil }

func (h *Host) WindowClosePending() bool { return false }
