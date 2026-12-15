//go:build linux

package capture

import (
	"os"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/composite"
	"github.com/jezek/xgb/xproto"
)

// captureX11 reads only a Composite backing pixmap belonging to the requested
// process's application window. Never use GetImage on the root/screen: that
// could include other applications when this window is occluded.
// The subprocess boundary bounds even a stuck X server/authentication handshake.
func captureX11(req request) (Result, *Error) {
	started := time.Now()
	if os.Getenv("DISPLAY") == "" {
		return Result{}, x11Error("capture_unavailable", "x11_display_required")
	}
	c, err := xgb.NewConn()
	if err != nil {
		return Result{}, x11Error("capture_unavailable", "x11_connection")
	}
	defer c.Close()
	if err = composite.Init(c); err != nil {
		return Result{}, x11Error("capture_unavailable", "xcomposite_extension")
	}
	version, err := composite.QueryVersion(c, 0, 4).Reply()
	if err != nil || version == nil || (version.MajorVersion == 0 && version.MinorVersion < 2) {
		return Result{}, x11Error("capture_unavailable", "xcomposite_version")
	}
	before, cause := snapshotX11(c, xproto.Window(req.ChildHWND), req.OwnerPID)
	if cause != nil {
		return Result{}, cause
	}
	format, cause := formatX11(xproto.Setup(c), before)
	if cause != nil {
		return Result{}, cause
	}
	// Automatic redirection preserves normal screen presentation. It works with
	// an existing compositor and is released with this connection on every exit.
	if err = composite.RedirectWindowChecked(c, before.window, composite.RedirectAutomatic).Check(); err != nil {
		return Result{}, x11Error("capture_unavailable", "xcomposite_redirect")
	}
	defer composite.UnredirectWindow(c, before.window, composite.RedirectAutomatic)
	pixmap, err := xproto.NewPixmapId(c)
	if err != nil {
		return Result{}, x11Error("capture_failed", "pixmap_id")
	}
	if err = composite.NameWindowPixmapChecked(c, before.window, pixmap).Check(); err != nil {
		return Result{}, x11Error("capture_unavailable", "window_backing_pixmap")
	}
	defer xproto.FreePixmap(c, pixmap)
	geometry, err := xproto.GetGeometry(c, xproto.Drawable(pixmap)).Reply()
	// The named pixmap includes the X border. Crop to the owned client area.
	if err != nil || geometry == nil || geometry.Depth != before.depth || int(geometry.Width) != format.width+2*int(before.border) || int(geometry.Height) != format.height+2*int(before.border) || before.border > 32767 {
		return Result{}, x11Error("target_changed", "pixmap_geometry")
	}
	pixels, err := xproto.GetImage(c, xproto.ImageFormatZPixmap, xproto.Drawable(pixmap), int16(before.border), int16(before.border), uint16(format.width), uint16(format.height), 0xffffffff).Reply()
	if err != nil || pixels == nil || pixels.Depth != before.depth {
		return Result{}, x11Error("capture_failed", "window_pixels")
	}
	after, cause := snapshotX11(c, xproto.Window(req.ChildHWND), req.OwnerPID)
	if cause != nil {
		return Result{}, cause
	}
	if before != after {
		return Result{}, x11Error("target_changed", "identity_geometry_recheck")
	}
	png, err := format.encode(pixels.Data)
	if err != nil {
		return Result{}, x11Error("capture_failed", "pixel_encoding")
	}
	return Result{PNG: png, Width: format.width, Height: format.height, Metadata: Metadata{
		Source: "linux-xcomposite-window", ShellHWND: uint64(before.owner), ChildHWND: uint64(before.window), OwnerPID: req.OwnerPID,
		Before: before.geometry, After: after.geometry, StartedAt: started, CompletedAt: time.Now(),
		TimestampBasis: "host_wall_clock_capture_interval", PixelFormat: "png",
		ColorLimitation:         "X11 TrueColor channels scaled to 8-bit sRGB without color-profile conversion; alpha flattened against black",
		HostAnnotationsIncluded: true, OSCursorExcluded: true, Consistency: "same_owned_window_and_geometry_before_after_capture",
	}}, nil
}
