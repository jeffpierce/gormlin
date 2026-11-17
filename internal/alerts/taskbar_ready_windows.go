//go:build windows

package alerts

// Ready is closed once the taskbar sink has finished starting, available or
// not; the badge delivery writes the current badge then.
func (s *taskbarBadgeSender) Ready() <-chan struct{} { return s.ready }
