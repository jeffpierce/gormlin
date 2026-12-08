// Package securecapture decides whether a secure browser surface may be shown.
//
// A secure page is shown only after its window was excluded from screen
// capture and the operating system read the exclusion back as on. The native
// layer (internal/browser/cef) applies the exclusion and reads it back right
// before it would show a secure surface: the top-level window on Windows (the
// whole window is the unit of exclusion there), each secure page's own window
// on macOS, and every secure popup window on both. It hands what it saw to
// Decide and shows the surface only on a yes. Otherwise the surface stays
// hidden, the operator reads WithheldMessage instead, and the native cause is
// logged.
//
// Linux is not gated: X11 has no per-window capture exclusion, and how Linux
// should behave is not decided yet, so Linux keeps its earlier behavior.
package securecapture

import "fmt"

// WithheldMessage is what the operator reads in place of a secure page that
// could not be protected from screen capture.
const WithheldMessage = "This secure page can't be protected from screen capture on this display, so it isn't shown"

// NoticeCode is the stable code of the secure notice that carries
// WithheldMessage for a secure popup that was not shown.
const NoticeCode = "secure_capture_unprotected"

// Surface names the native window whose exclusion was read back.
type Surface int

// Surfaces, as the native gate numbers them (shim_secure_capture.h).
const (
	// SurfaceTopLevel is the whole Gormlin window (Windows), excluded while a
	// secure tab is on stage.
	SurfaceTopLevel Surface = 1
	// SurfacePageWindow is a secure page's own window (macOS).
	SurfacePageWindow Surface = 2
	// SurfacePopupWindow is a popup window a secure tab opened.
	SurfacePopupWindow Surface = 3
)

func (s Surface) String() string {
	switch s {
	case SurfaceTopLevel:
		return "top_level_window"
	case SurfacePageWindow:
		return "page_window"
	case SurfacePopupWindow:
		return "popup_window"
	}
	return fmt.Sprintf("unknown_surface_%d", int(s))
}

// Observation is what the native gate saw just before it would show a secure
// surface.
type Observation struct {
	Surface Surface
	// Handle is the secure tab being shown, or for a popup the tab that opened it.
	Handle int
	// BrowserID is the native browser id when the gate knows it, else 0.
	BrowserID int
	// WindowFound is false when there was no native window to exclude.
	WindowFound bool
	// Applied is true when the call that sets the exclusion reported success.
	Applied bool
	// Readback is the exclusion state the OS reported afterwards: the display
	// affinity on Windows, the NSWindowSharingType on macOS.
	Readback uint32
	// NativeError is the OS error of a failed set call (GetLastError on
	// Windows), 0 when none.
	NativeError uint32
}

// Display affinity values Windows reports (GetWindowDisplayAffinity).
const (
	windowsAffinityNone               = 0x00
	windowsAffinityMonitor            = 0x01 // content shows only on a monitor; captures see the window blank
	windowsAffinityExcludeFromCapture = 0x11
)

// macSharingNone is NSWindowSharingNone: the window is left out of captures.
const macSharingNone = 0

// Excluded reports whether readback, as goos's window system reports it, keeps
// the window's content out of screen captures. On Windows that is
// WDA_EXCLUDEFROMCAPTURE, or WDA_MONITOR, which is what Windows before 10
// version 2004 applies in its place (captures show the window blank). On
// macOS it is NSWindowSharingNone.
func Excluded(goos string, readback uint32) bool {
	switch goos {
	case "windows":
		return readback == windowsAffinityExcludeFromCapture || readback == windowsAffinityMonitor
	case "darwin":
		return readback == macSharingNone
	}
	return false
}

// Gated reports whether goos's secure surfaces pass this gate. Linux does not:
// it keeps its earlier behavior until it is decided.
func Gated(goos string) bool { return goos == "windows" || goos == "darwin" }

// Causes a surface is withheld for. They are stable codes for logs.
const (
	CauseWindowUnavailable   = "native_window_unavailable"
	CauseNotApplied          = "exclusion_not_applied"
	CauseReadbackNotExcluded = "readback_not_excluded"
)

// Decision is whether a secure surface may be shown.
type Decision struct {
	Show bool
	// Cause is why it may not, one of the Cause codes; "" when it may.
	Cause string
}

// Decide says whether the surface o describes may be shown on goos. It may
// only when a window was found, the exclusion was applied and the OS read it
// back as excluded. Platforms the gate does not cover (Linux) are shown, as
// before.
func Decide(goos string, o Observation) Decision {
	switch {
	case !Gated(goos):
		return Decision{Show: true}
	case !o.WindowFound:
		return Decision{Cause: CauseWindowUnavailable}
	case !o.Applied:
		return Decision{Cause: CauseNotApplied}
	case !Excluded(goos, o.Readback):
		return Decision{Cause: CauseReadbackNotExcluded}
	}
	return Decision{Show: true}
}
