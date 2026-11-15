//go:build darwin || linux

package shell

import (
	"fmt"
)

// Done is the actual CEF WindowDelegate destruction signal. The application
// may now leave its run wait and shut down the shared browser host.
func (s *Shell) Done() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.done
}

func (s *Shell) Err() error {
	if s == nil {
		return fmt.Errorf("shell: CEF shell is unavailable")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.terminalErr
}
