//go:build windows

package shell

// Done closes after CEF reports destruction of the owning top-level window.
func (s *Shell) Done() <-chan struct{} { return s.done }

func (s *Shell) Err() error {
	select {
	case <-s.done:
		return s.terminalErr
	default:
		return nil
	}
}
