//go:build windows

package computeruse

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

var (
	procIndicatorDPI         = user32.NewProc("GetDpiForWindow")
	procIndicatorRegion      = user32.NewProc("SetWindowRgn")
	procIndicatorRoundRegion = gdi32.NewProc("CreateRoundRectRgn")
)

func scaledIndicator(value int, dpi uint32) int32 {
	if dpi == 0 {
		dpi = 96
	}
	return int32((value*int(dpi) + 48) / 96)
}

func (i *nativeIndicator) setFont(dpi uint32) {
	if dpi == 0 {
		dpi = 96
	}
	i.dpi = dpi
	// Segoe UI is Gormlin's native/system fallback for the bundled Inter face.
	face, _ := windows.UTF16PtrFromString("Segoe UI")
	makeFont := func(size, weight int) uintptr {
		height := -scaledIndicator(size, dpi)
		font, _, _ := procCreateFont.Call(uintptr(uint32(height)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
		return font
	}
	if font := makeFont(14, 600); font != 0 {
		procSendMessage.Call(i.text, wmSetFont, font, 1)
		procSendMessage.Call(i.button, wmSetFont, font, 1)
		if i.font != 0 {
			procDeleteObject.Call(i.font)
		}
		i.font = font
	}
	if font := makeFont(12, 400); font != 0 {
		procSendMessage.Call(i.detail, wmSetFont, font, 1)
		if i.detailFont != 0 {
			procDeleteObject.Call(i.detailFont)
		}
		i.detailFont = font
	}
	place := func(hwnd uintptr, x, y, w, h int) {
		procSetWindowPos.Call(hwnd, 0, uintptr(scaledIndicator(x, dpi)), uintptr(scaledIndicator(y, dpi)), uintptr(scaledIndicator(w, dpi)), uintptr(scaledIndicator(h, dpi)), positionNoActivate)
	}
	place(i.text, 18, 10, 400, 22)
	place(i.detail, 18, 35, 400, 20)
	place(i.button, 434, 12, 108, 44)
}

func (i *nativeIndicator) position(dpi uint32) {
	var area nativeRect
	if ok, _, _ := procSystemParametersInfo.Call(0x0030, 0, uintptr(unsafe.Pointer(&area)), 0); ok == 0 {
		return
	}
	width, height := scaledIndicator(560, dpi), scaledIndicator(68, dpi)
	x, y := area.Left+(area.Right-area.Left-width)/2, area.Top+scaledIndicator(12, dpi)
	procSetWindowPos.Call(i.hwnd, ^uintptr(0), uintptr(int64(x)), uintptr(int64(y)), uintptr(width), uintptr(height), positionNoActivate)
	radius := scaledIndicator(20, dpi)
	region, _, _ := procIndicatorRoundRegion.Call(0, 0, uintptr(width+1), uintptr(height+1), uintptr(radius), uintptr(radius))
	if region != 0 {
		if ok, _, _ := procIndicatorRegion.Call(i.hwnd, region, 1); ok == 0 {
			procDeleteObject.Call(region)
		}
	}
}
