//go:build windows

package cef

import "testing"

// On Windows the error_code is the exit code itself (base/process/kill_win.cc),
// so no POSIX decoding applies: 77 is 77, and an exception code stays whole.
func TestHelperExitTakesWindowsCodesAsIs(t *testing.T) {
	for raw, cause := range map[int64]string{
		77:         "helper_sandbox_refused",
		70:         "helper_bootstrap_failed",
		77 << 8:    "",
		0:          "",
		0xC0000005: "",
	} {
		if got := HelperExitCause(raw); got != cause {
			t.Errorf("HelperExitCause(%#x) = %q, want %q", raw, got, cause)
		}
		if status, signal, exited := childExit(raw); status != raw || signal != 0 || !exited {
			t.Errorf("childExit(%#x) = %d, %d, %v", raw, status, signal, exited)
		}
	}
}
