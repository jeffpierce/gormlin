//go:build windows

package cef

func (h *Host) validateNativeRetirement() error          { return nil }
func (h *Host) markNativeRetired()                       {}
func (h *Host) reopenPlatformAdmission()                 {}
func (h *Host) retirePlatformObservers() <-chan struct{} { return nil } // run joins its watchdog before done
