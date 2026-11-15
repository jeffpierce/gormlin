//go:build linux

package cef

func (h *Host) validateNativeRetirement() error          { return activeMainThread.Load().validateEngine(h) }
func (h *Host) markNativeRetired()                       { activeMainThread.Load().markEngineRetired() }
func (h *Host) reopenPlatformAdmission()                 { h.reopenShutdownAdmission() }
func (h *Host) retirePlatformObservers() <-chan struct{} { return nil }
