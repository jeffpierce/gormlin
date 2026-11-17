//go:build linux

package shell

// Linux has no status icon: none is wanted, so the
// shared window lifecycle has nothing to start or stop here.
func (s *Shell) startTray() error { return nil }

func (s *Shell) stopTray() {}

// TrayStatusChanged has no status icon to update on Linux.
func (s *Shell) TrayStatusChanged() {}

// OnTaskbarRecreated has no taskbar overlay to restore on Linux.
func (s *Shell) OnTaskbarRecreated(func()) {}
