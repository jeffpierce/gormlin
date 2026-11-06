//go:build windows || linux

package cef

// windowLiveResize is macOS-only state (live_resize_darwin.go); elsewhere
// every bounds observation is final.
func (h *Host) windowLiveResize() bool { return false }
