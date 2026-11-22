package lanui

import (
	"errors"
	"fmt"
	"net"
	"runtime"
	"syscall"
	"testing"

	"github.com/gorilla/websocket"
)

func TestViewerDisconnectClassification(t *testing.T) {
	reset := syscall.ECONNRESET
	if runtime.GOOS == "windows" {
		reset = syscall.Errno(10054) // WSAECONNRESET from wsarecv and wsasend.
	}
	readReset := fmt.Errorf("lanui: websocket read: %w", &net.OpError{Op: "read", Err: reset})
	writeReset := &net.OpError{Op: "write", Err: reset}
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"phone reset and close reply reset", errors.Join(readReset, writeReset), true},
		{"browser close without status", errors.Join(&websocket.CloseError{Code: websocket.CloseNoStatusReceived}, websocket.ErrCloseSent), true},
		{"reset with cleanup failure", errors.Join(readReset, errors.New("endpoint cleanup failed")), false},
		{"protocol failure", &websocket.CloseError{Code: websocket.CloseProtocolError}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsViewerDisconnect(tt.err); got != tt.want {
				t.Fatalf("IsViewerDisconnect(%v) = %t, want %t", tt.err, got, tt.want)
			}
		})
	}
}
