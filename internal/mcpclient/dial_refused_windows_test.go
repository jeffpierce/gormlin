//go:build windows

package mcpclient

import (
	"net"
	"os"
	"testing"
)

// The shape net returns on Windows for a refused dial: "dial tcp …: connectex:
// No connection could be made because the target machine actively refused it."
func TestDialRefusedMatchesConnectExByNumber(t *testing.T) {
	err := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connectex", wsaeConnRefused)}
	if end := classifyTransport(err); end.cause.Type != "dial_refused" {
		t.Fatalf("connectex refusal = %+v", end)
	}
}
