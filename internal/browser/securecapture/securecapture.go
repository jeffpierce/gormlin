// Package securecapture decides whether a secure browser surface may be shown.
//
// On Windows a secure page is shown only after its window was excluded from
// screen capture and Windows read the exclusion back as on. The native layer
// (internal/browser/cef) applies the exclusion and reads it back right before
// it would show a secure surface: the top-level window (the whole window is
// the unit of exclusion there) and every secure popup window. It hands what
// it saw to Decide and shows the surface only on a yes. Otherwise the surface
// stays hidden, the operator reads WithheldMessage instead, and the native
// cause is logged.
//
// macOS has no supported per-window exclusion: Apple documents
// NSWindowSharingNone as a legacy value that is not to be used to hide content
// from capture. The native layer still asks for it and reads it back, and the
// result is reported as requested, never as excluded. macOS shows its secure
// surfaces as it did before; capture protection there is best effort until it
// is decided.
//
// Linux is not gated: X11 has no per-window capture exclusion, and Linux keeps
// its secure tabs, shown without capture protection.
package securecapture

import "fmt"

// WithheldMessage is what the operator reads in place of a secure page that
// could not be protected from screen capture.
const WithheldMessage = "This secure page can't be protected from screen capture on this display, so it isn't shown"

// DevToolsWithheldMessage is what the operator reads when DevTools is not
// opened for a secure page because its window can't be gated.
const DevToolsWithheldMessage = "DevTools can't be protected from screen capture here, so it isn't opened for this secure page"

// CauseDevToolsNotGated: Chrome builds and shows the DevTools window itself,
// so its exclusion can't be applied and read back before it is shown.
const CauseDevToolsNotGated = "devtools_window_not_capture_gated"

// DevToolsOpens reports whether a secure page's DevTools window may open on
// goos. On Windows, where a secure surface is shown only once its exclusion
// reads back, Chrome shows the DevTools window before Gormlin can gate it, so
// it is not opened. On macOS it goes through the same request and read-back as
// a secure popup window (requested, not proven); Linux has no exclusion.
func DevToolsOpens(goos string) bool { return !Gated(goos) }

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
	// SurfaceDevTools is the DevTools window for a secure page.
	SurfaceDevTools Surface = 4
)

func (s Surface) String() string {
	switch s {
	case SurfaceTopLevel:
		return "top_level_window"
	case SurfacePageWindow:
		return "page_window"
	case SurfacePopupWindow:
		return "popup_window"
	case SurfaceDevTools:
		return "devtools_window"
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

// macSharingNone is NSWindowSharingNone: what was asked for, read back. It is
// not proof that captures leave the window out (see the package comment).
const macSharingNone = 0

// Excluded reports whether readback, as goos's window system reports it, keeps
// the window's content out of screen captures. Only Windows can say so: that
// is WDA_EXCLUDEFROMCAPTURE, or WDA_MONITOR, which is what Windows before 10
// version 2004 applies in its place (captures show the window blank). macOS
// never proves it.
func Excluded(goos string, readback uint32) bool {
	return goos == "windows" &&
		(readback == windowsAffinityExcludeFromCapture || readback == windowsAffinityMonitor)
}

// Requested reports whether readback shows the exclusion was at least asked
// for and taken: on macOS, NSWindowSharingNone read back.
func Requested(goos string, readback uint32) bool {
	switch goos {
	case "windows":
		return Excluded(goos, readback)
	case "darwin":
		return readback == macSharingNone
	}
	return false
}

// Gated reports whether goos's secure surfaces are withheld when the
// exclusion is not read back on. Only Windows: macOS shows as before (its
// exclusion is best effort, see the package comment) and Linux has none.
func Gated(goos string) bool { return goos == "windows" }

// Requests reports whether the native layer asks goos for an exclusion and
// reads it back before a secure surface is shown.
func Requests(goos string) bool { return goos == "windows" || goos == "darwin" }

// Causes a surface is withheld for. They are stable codes for logs.
const (
	CauseWindowUnavailable   = "native_window_unavailable"
	CauseNotApplied          = "exclusion_not_applied"
	CauseReadbackNotExcluded = "readback_not_excluded"
)

// PopupRetiredCause is the receipt cause on a Secure popup that was refused
// and retired unshown because its window failed the capture gate; the gate's
// own line carries the native cause.
const PopupRetiredCause = "secure_popup_not_shown_capture_unprotected"

// Protection is what the read-back says about capture, for logs.
const (
	// ProtectionExcluded: the OS reads the exclusion back as on (Windows).
	ProtectionExcluded = "excluded"
	// ProtectionRequested: the exclusion was asked for and read back, which on
	// macOS is not proof that captures leave the window out.
	ProtectionRequested = "requested_not_proven"
	// ProtectionFailed: the exclusion could not be applied or read back.
	ProtectionFailed = "failed"
	// ProtectionNone: the platform has no exclusion to ask for (Linux).
	ProtectionNone = "unsupported"
)

// Decision is whether a secure surface may be shown.
type Decision struct {
	Show bool
	// Protection is one of the Protection values.
	Protection string
	// Cause is why the exclusion is not in place, one of the Cause codes; ""
	// when it is (or, on Linux, when there is none to ask for).
	Cause string
}

// Decide says whether the surface o describes may be shown on goos. On
// Windows it may only when a window was found, the exclusion was applied and
// Windows read it back as excluded. macOS shows as before, with what its
// request came to; Linux shows as before.
func Decide(goos string, o Observation) Decision {
	if !Requests(goos) {
		return Decision{Show: true, Protection: ProtectionNone}
	}
	cause := ""
	switch {
	case !o.WindowFound:
		cause = CauseWindowUnavailable
	case !o.Applied:
		cause = CauseNotApplied
	case !Requested(goos, o.Readback):
		cause = CauseReadbackNotExcluded
	}
	switch {
	case cause != "":
		return Decision{Show: !Gated(goos), Protection: ProtectionFailed, Cause: cause}
	case Excluded(goos, o.Readback):
		return Decision{Show: true, Protection: ProtectionExcluded}
	}
	return Decision{Show: true, Protection: ProtectionRequested}
}
