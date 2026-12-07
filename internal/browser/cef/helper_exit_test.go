package cef

import "testing"

// The two helper refusal statuses observed on the 2026-12-07 macOS witness
// (0.1.1760+d4ba2e04): 77 from a helper outside Seatbelt, 70 from a helper
// whose bootstrap failed in the process gate. Anything else is the engine's.
func TestHelperExitCause(t *testing.T) {
	for code, want := range map[int64]string{
		77:         "helper_sandbox_refused",
		70:         "helper_bootstrap_failed",
		0:          "",
		1:          "",
		133:        "",
		0xC0000005: "",
	} {
		if got := HelperExitCause(code); got != want {
			t.Errorf("HelperExitCause(%d) = %q, want %q", code, got, want)
		}
	}
}
