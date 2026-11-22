package lanui

import "syscall"

func isWindowsConnectionReset(err error) bool {
	return err == syscall.WSAECONNRESET
}
