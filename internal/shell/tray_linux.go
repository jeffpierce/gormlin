//go:build linux

package shell

// Linux has no status icon: none is wanted, so the
// shared window lifecycle has nothing to start or stop here.
func (s *Shell) startTray() error { return nil }

func (s *Shell) stopTray() {}
