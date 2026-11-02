//go:build linux

package computeruse

// platformSessionError refuses a session the platform cannot serve, with the
// typed cause naming why (a Wayland session, a missing DISPLAY).
func platformSessionError() error {
	if f := checkLinuxSession(); f != nil {
		return &refusalError{f.cause, f.msg}
	}
	return nil
}
