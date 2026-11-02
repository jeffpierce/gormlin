//go:build linux

package computeruse

import "os"

// checkLinuxSession admits only an X11 session. A Wayland session has no
// supported pointer/keyboard injection or foreign-window capture path here (a
// portal is not wired), so it is refused with the session type named.
func checkLinuxSession() *linuxFail {
	session := os.Getenv("XDG_SESSION_TYPE")
	if session == "wayland" {
		return fail("linux_wayland_session_unsupported", "computer_use on Linux needs an X11 session; XDG_SESSION_TYPE is %q and no Wayland portal backend exists", session)
	}
	if os.Getenv("DISPLAY") == "" {
		shown := session
		if shown == "" {
			shown = "unset"
		}
		return fail("linux_x11_display_missing", "DISPLAY is not set (XDG_SESSION_TYPE=%s); computer_use on Linux talks to an X11 display", shown)
	}
	return nil
}
