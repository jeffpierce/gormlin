//go:build windows

package jobprocess

import (
	"strings"
	"testing"
)

// The NTSTATUS access violation text has three inserts in ntdll's message
// table; none may reach the log as "%p"/"%s".
func TestExitCodeMessageHasNoUnfilledInserts(t *testing.T) {
	for _, code := range []uint32{0xC0000005, 0xC0000142, 0xC0000374, 0x80070005} {
		msg := exitCodeMessage(code)
		if msg == "" || strings.Contains(msg, "%") {
			t.Errorf("%08X: message %q is empty or has an unfilled insert", code, msg)
		}
	}
	if got, want := exitCodeMessage(0xC0000005), "The instruction at <address> referenced memory at <address>. The memory could not be <value>."; got != want {
		t.Errorf("0xC0000005: got %q, want %q", got, want)
	}
}
