//go:build !windows

package cef

import "testing"

// On macOS and Linux CEF hands over the raw waitpid status
// (base/process/kill_posix.cc). A helper that exits 77 arrives as 77<<8.
func TestHelperExitDecodesWaitStatus(t *testing.T) {
	for _, tc := range []struct {
		raw            int64
		status, signal int64
		exited         bool
		cause          string
	}{
		{77 << 8, 77, 0, true, "helper_sandbox_refused"},
		{70 << 8, 70, 0, true, "helper_bootstrap_failed"},
		{0, 0, 0, true, ""},
		{1 << 8, 1, 0, true, ""},
		{5, 0, 5, false, ""},          // SIGTRAP, a Chromium CHECK
		{11 | 0x80, 0, 11, false, ""}, // SIGSEGV with a core dump
		{77, 0, 77, false, ""},        // a bare 77 is not an exit on POSIX
		{0x7f | 19<<8, 0, 0, false, ""},
	} {
		status, signal, exited := childExit(tc.raw)
		if status != tc.status || signal != tc.signal || exited != tc.exited {
			t.Errorf("childExit(%#x) = %d, %d, %v; want %d, %d, %v", tc.raw, status, signal, exited, tc.status, tc.signal, tc.exited)
		}
		if got := HelperExitCause(tc.raw); got != tc.cause {
			t.Errorf("HelperExitCause(%#x) = %q, want %q", tc.raw, got, tc.cause)
		}
	}
	if attrs := HelperExitAttrs(5); attrs[1] != int64(-1) || attrs[3] != int64(5) {
		t.Errorf("a signal death reads %v, want exit_status -1 and exit_signal 5", attrs)
	}
}
