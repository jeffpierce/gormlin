//go:build !windows

package lanui

func isWindowsConnectionReset(error) bool {
	return false
}
