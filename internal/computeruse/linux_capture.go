//go:build linux

package computeruse

import (
	"bytes"
	"image"
	"image/png"
	"time"

	"github.com/jezek/xgb/composite"
	"github.com/jezek/xgb/xproto"
)

const (
	maxCapturePixels  = 16777216
	captureSettleWait = 1500 * time.Millisecond
	captureSettleStep = 60 * time.Millisecond
)

// linuxScreenshot captures the window's client area from its XComposite off-screen
// pixmap, so another window covering it does not appear in the image. The image
// origin is Window.Bounds' top-left, the same origin pointer input uses.
func linuxScreenshot(id string) Response {
	x, f := openX11()
	if f != nil {
		return f.response()
	}
	defer x.close()
	w, f := parseWindowID(id)
	if f != nil {
		return f.response()
	}
	win, truncated, f := x.windowInfo(w)
	if f != nil {
		return f.response()
	}
	if win.State == "minimized" {
		return fail("window_minimized", "a minimized window has no pixels to capture; restore it first").response()
	}
	if ok, f := x.viewable(w); f != nil || !ok {
		if f != nil {
			return f.response()
		}
		return fail("window_not_viewable", "window %d is not mapped, so it has nothing to capture", w).response()
	}
	b := win.Bounds
	if b.Width < 1 || b.Height < 1 || b.Width > 16384 || b.Height > 16384 || b.Width*b.Height > maxCapturePixels {
		return fail("window_size_out_of_range", "window is %dx%d", b.Width, b.Height).response()
	}
	data, f := x.capture(w, b)
	if f != nil {
		return f.response()
	}
	img := image.NewRGBA(image.Rect(0, 0, b.Width, b.Height))
	for i := 0; i+3 < len(data); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = data[i+2], data[i+1], data[i], 0xff
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return fail("png_encode_failed", "%v", err).response()
	}
	linuxTrace("captured window %d %dx%d, %d png bytes", w, b.Width, b.Height, buf.Len())
	return Response{OK: true, Window: &win, Screenshot: buf.Bytes(), Truncated: truncated}
}

func (x *x11) capture(w xproto.Window, b Rect) ([]byte, *linuxFail) {
	if err := composite.Init(x.c); err != nil {
		return nil, fail("linux_composite_unavailable", "the X server has no Composite extension, so a window cannot be captured while covered: %v", err)
	}
	if err := composite.RedirectWindowChecked(x.c, w, composite.RedirectAutomatic).Check(); err != nil {
		return nil, fail("screenshot_capture_failed", "redirecting window %d: %v", w, err)
	}
	defer composite.UnredirectWindow(x.c, w, composite.RedirectAutomatic)
	pix, err := xproto.NewPixmapId(x.c)
	if err != nil {
		return nil, fail("screenshot_capture_failed", "allocating a pixmap id: %v", err)
	}
	if err := composite.NameWindowPixmapChecked(x.c, w, pix).Check(); err != nil {
		return nil, fail("screenshot_capture_failed", "naming the window pixmap: %v", err)
	}
	defer xproto.FreePixmap(x.c, pix)
	// Redirecting makes the application repaint, so the first read can hold
	// unpainted (black) areas. Read until two consecutive reads agree.
	var previous []byte
	deadline := time.Now().Add(captureSettleWait)
	for {
		reply, err := xproto.GetImage(x.c, xproto.ImageFormatZPixmap, xproto.Drawable(pix), 0, 0, uint16(b.Width), uint16(b.Height), 0xffffffff).Reply()
		if err != nil {
			return nil, fail("screenshot_capture_failed", "reading the window pixmap: %v", err)
		}
		if len(reply.Data) != b.Width*b.Height*4 {
			return nil, fail("screenshot_format_unsupported", "depth %d image carries %d bytes for %dx%d; only 32 bits per pixel is handled", reply.Depth, len(reply.Data), b.Width, b.Height)
		}
		if bytes.Equal(previous, reply.Data) {
			return reply.Data, nil
		}
		if time.Now().After(deadline) {
			linuxTrace("window %d kept changing for %v; returning the last read", w, captureSettleWait)
			return reply.Data, nil
		}
		previous = reply.Data
		time.Sleep(captureSettleStep)
	}
}
