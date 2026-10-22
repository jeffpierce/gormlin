//go:build windows

package shell

import "fmt"

func (s *Shell) TaskbarReady() <-chan struct{} {
	if s == nil {
		return nil
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.host == nil {
		return nil
	}
	return a.host.TaskbarReady()
}

func (s *Shell) TaskbarReadyError() error {
	if s == nil {
		return fmt.Errorf("shell: taskbar readiness is unavailable")
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.host == nil {
		return fmt.Errorf("shell: CEF taskbar readiness is unavailable")
	}
	return nil
}
