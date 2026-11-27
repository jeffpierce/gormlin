//go:build !windows

package mcpclient

import (
	"net"
	"os"
	"syscall"
	"testing"
)

func TestDialRefusedMatchesECONNREFUSED(t *testing.T) {
	err := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	if end := classifyTransport(err); end.cause.Type != "dial_refused" || end.effect != "none" {
		t.Fatalf("refusal = %+v", end)
	}
}
