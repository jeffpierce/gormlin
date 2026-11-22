package lanui

import (
	"net"
	"syscall"

	"github.com/gorilla/websocket"
)

// IsViewerDisconnect reports whether every cause is an expected end of the
// page transport. A joined close error must not hide an unrelated failure.
func IsViewerDisconnect(err error) bool {
	switch cause := err.(type) {
	case interface{ Unwrap() []error }:
		parts := cause.Unwrap()
		for _, part := range parts {
			if !IsViewerDisconnect(part) {
				return false
			}
		}
		return len(parts) > 0
	case *websocket.CloseError:
		switch cause.Code {
		case websocket.CloseNormalClosure, websocket.CloseGoingAway,
			websocket.CloseNoStatusReceived, websocket.CloseAbnormalClosure:
			return true
		}
	case interface{ Unwrap() error }:
		return IsViewerDisconnect(cause.Unwrap())
	}
	return err == ErrPageChannelClosed || err == websocket.ErrCloseSent ||
		err == net.ErrClosed || err == syscall.ECONNRESET || err == syscall.EPIPE ||
		isWindowsConnectionReset(err)
}
