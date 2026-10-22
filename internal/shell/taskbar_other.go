//go:build !windows

package shell

import "fmt"

func (s *Shell) TaskbarReady() <-chan struct{} { return nil }

func (s *Shell) TaskbarReadyError() error {
	return fmt.Errorf("shell: native taskbar readiness requires Windows")
}
