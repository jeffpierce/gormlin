//go:build !windows

package cef

// childExit decodes the error_code CEF reports for a dead child. On POSIX it
// is the raw waitpid status: base/process/kill_posix.cc
// GetTerminationStatusImpl stores `*exit_code = status`. A normal exit
// (WIFEXITED) carries its code in bits 8-15; a signal death (WIFSIGNALED)
// carries the signal in the low 7 bits. 0x7f there is a stopped child, which
// is neither.
func childExit(code int64) (status, signal int64, exited bool) {
	switch low := code & 0x7f; low {
	case 0:
		return (code >> 8) & 0xff, 0, true
	case 0x7f:
		return 0, 0, false
	default:
		return 0, low, false
	}
}
