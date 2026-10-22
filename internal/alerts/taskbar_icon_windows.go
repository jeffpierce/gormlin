//go:build windows

package alerts

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"math"
	"sync"
	"unsafe"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/assets"
)

var (
	user32       = windows.NewLazySystemDLL("user32.dll")
	gdi32        = windows.NewLazySystemDLL("gdi32.dll")
	createIcon   = user32.NewProc("CreateIconIndirect")
	destroyIcon  = user32.NewProc("DestroyIcon")
	createDIB    = gdi32.NewProc("CreateDIBSection")
	createBitmap = gdi32.NewProc("CreateBitmap")
	deleteObject = gdi32.NewProc("DeleteObject")
)

type iconColor struct{ r, g, b byte }

var (
	amberBackground = iconColor{240, 177, 53}  // oklch(.80 .15 80)
	amberForeground = iconColor{16, 10, 3}     // oklch(.15 .02 80)
	redBackground   = iconColor{255, 145, 136} // oklch(.80 .16 25), clipped to sRGB
	redForeground   = iconColor{19, 8, 7}      // oklch(.15 .02 25)
)

type TaskbarBadgeFontError struct{ Reason string }

func (e *TaskbarBadgeFontError) Error() string {
	return "alerts: taskbar badge font unavailable: " + e.Reason
}

var (
	badgeFontOnce sync.Once
	badgeFont     *opentype.Font
	badgeFontErr  error
)

func interBadgeFont() (*opentype.Font, error) {
	badgeFontOnce.Do(func() {
		bundle := assets.Bundle()
		matches, err := fs.Glob(bundle, "assets/Inter-700-*.ttf")
		if err != nil {
			badgeFontErr = &TaskbarBadgeFontError{Reason: "embedded Inter-700 glob failed"}
			return
		}
		if len(matches) != 1 {
			badgeFontErr = &TaskbarBadgeFontError{Reason: "embedded Inter-700 asset is missing or ambiguous"}
			return
		}
		raw, err := fs.ReadFile(bundle, matches[0])
		if err != nil {
			badgeFontErr = &TaskbarBadgeFontError{Reason: "embedded Inter-700 asset could not be read"}
			return
		}
		badgeFont, err = opentype.Parse(raw)
		if err != nil {
			badgeFontErr = &TaskbarBadgeFontError{Reason: "embedded Inter-700 asset could not be parsed"}
		}
	})
	return badgeFont, badgeFontErr
}

func makeIcon(label string, background, foreground iconColor) (uintptr, error) {
	if label == "" {
		return 0, errors.New("alerts: empty taskbar badge label")
	}
	face, visible, err := fitBadgeFace(label)
	if err != nil {
		return 0, err
	}
	defer face.Close()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	paintRoundBadge(img, background)
	bounds, _ := font.BoundString(face, visible)
	d := font.Drawer{Dst: img, Src: image.NewUniform(color.NRGBA{R: foreground.r, G: foreground.g, B: foreground.b, A: 255}), Face: face, Dot: fixed.Point26_6{
		X: (fixed.I(16)-(bounds.Max.X-bounds.Min.X))/2 - bounds.Min.X,
		Y: (fixed.I(16)-(bounds.Max.Y-bounds.Min.Y))/2 - bounds.Min.Y,
	}}
	d.DrawString(visible)
	return createIconBitmap(img)
}

func fitBadgeFace(label string) (font.Face, string, error) {
	f, err := interBadgeFont()
	if err != nil {
		return nil, "", err
	}
	for size := 14; size >= 5; size-- {
		face, faceErr := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(size), DPI: 96, Hinting: font.HintingFull})
		if faceErr != nil {
			return nil, "", fmt.Errorf("alerts: create Inter-700 face: %w", faceErr)
		}
		bounds, _ := font.BoundString(face, label)
		if bounds.Max.X-bounds.Min.X <= fixed.I(14) && bounds.Max.Y-bounds.Min.Y <= fixed.I(14) {
			return face, label, nil
		}
		face.Close()
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 12, DPI: 96, Hinting: font.HintingFull})
	if err != nil {
		return nil, "", fmt.Errorf("alerts: create Inter-700 overflow face: %w", err)
	}
	return face, "+", nil // 16px cannot show an arbitrary count; description keeps the exact value.
}

func paintRoundBadge(img *image.NRGBA, c iconColor) {
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			inside := 0
			for sy := 0; sy < 4; sy++ {
				for sx := 0; sx < 4; sx++ {
					px, py := float64(x)+(float64(sx)+.5)/4, float64(y)+(float64(sy)+.5)/4
					cx, cy := math.Max(3, math.Min(12, px)), math.Max(3, math.Min(12, py))
					if (px-cx)*(px-cx)+(py-cy)*(py-cy) <= 9 {
						inside++
					}
				}
			}
			img.SetNRGBA(x, y, color.NRGBA{R: c.r, G: c.g, B: c.b, A: uint8(inside * 255 / 16)})
		}
	}
}

func createIconBitmap(img *image.NRGBA) (uintptr, error) {
	var bits unsafe.Pointer
	info := dibInfo{Size: uint32(unsafe.Sizeof(dibInfo{})), Width: 16, Height: -16, Planes: 1, BitCount: 32}
	colorBitmap, _, callErr := createDIB.Call(0, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if colorBitmap == 0 || bits == nil {
		return 0, fmt.Errorf("alerts: CreateDIBSection failed: %w", callErr)
	}
	colorHandle := uintptr(colorBitmap)
	defer deleteObject.Call(colorHandle)
	pixels := unsafe.Slice((*byte)(bits), 16*16*4)
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := img.NRGBAAt(x, y)
			a := int(c.A)
			i := (y*16 + x) * 4
			pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = uint8(int(c.B)*a/255), uint8(int(c.G)*a/255), uint8(int(c.R)*a/255), c.A
		}
	}
	mask, _, maskErr := createBitmap.Call(16, 16, 1, 1, 0)
	if mask == 0 {
		return 0, fmt.Errorf("alerts: CreateBitmap mask failed: %w", maskErr)
	}
	defer deleteObject.Call(mask)
	icon, _, iconErr := createIcon.Call(uintptr(unsafe.Pointer(&iconInfo{Flags: 1, Color: colorHandle, Mask: mask})))
	if icon == 0 {
		return 0, fmt.Errorf("alerts: CreateIconIndirect failed: %w", iconErr)
	}
	return icon, nil
}

type dibInfo struct {
	Size                                                uint32
	Width, Height                                       int32
	Planes, BitCount                                    uint16
	Compression, SizeImage                              uint32
	XPelsPerMeter, YPelsPerMeter, ClrUsed, ClrImportant uint32
}
type iconInfo struct {
	Flags, XHotspot, YHotspot uint32
	Mask, Color               uintptr
}
