package cef

import "testing"

// The two helper refusal statuses observed on the 2026-12-07 macOS witness
// (0.1.1760+d4ba2e04): 77 from a helper outside Seatbelt, 70 from a helper
// whose bootstrap failed in the process gate. The raw error_code CEF reports
// is decoded per platform first (helper_exit_posix_test.go,
// helper_exit_windows_test.go); anything else is the engine's.
func TestHelperExitAttrsKeepTheirShape(t *testing.T) {
	attrs := HelperExitAttrs(0)
	if len(attrs) != 6 || attrs[0] != "exit_status" || attrs[2] != "exit_signal" || attrs[4] != "exit_cause" {
		t.Fatalf("HelperExitAttrs(0) = %v", attrs)
	}
}
