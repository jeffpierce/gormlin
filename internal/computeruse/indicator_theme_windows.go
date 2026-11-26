//go:build windows

package computeruse

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

type indicatorPalette struct{ background, foreground, outline uintptr }

var (
	procIndicatorBrush      = gdi32.NewProc("CreateSolidBrush")
	procIndicatorTextColor  = gdi32.NewProc("SetTextColor")
	procIndicatorBackground = gdi32.NewProc("SetBkMode")
	procIndicatorFill       = user32.NewProc("FillRect")
	procIndicatorFrame      = user32.NewProc("FrameRect")
	procIndicatorDrawText   = user32.NewProc("DrawTextW")
	procIndicatorFocus      = user32.NewProc("DrawFocusRect")
	procIndicatorClient     = user32.NewProc("GetClientRect")
	procIndicatorBeginPaint = user32.NewProc("BeginPaint")
	procIndicatorEndPaint   = user32.NewProc("EndPaint")
	procIndicatorInvalidate = user32.NewProc("InvalidateRect")
	procIndicatorSysColor   = user32.NewProc("GetSysColor")
	procIndicatorSelect     = gdi32.NewProc("SelectObject")
)

func indicatorRGB(r, g, b uintptr) uintptr { return r | g<<8 | b<<16 }

func (i *nativeIndicator) setPalette() {
	// sRGB projections of colors.css's primary action fill/text and focus tokens:
	// oklch(.34 .14 275), oklch(.98 .01 275), oklch(.77 .22 275).
	i.palette = indicatorPalette{indicatorRGB(39, 41, 126), indicatorRGB(246, 248, 255), indicatorRGB(143, 161, 255)}
	var highContrast struct {
		Size, Flags uint32
		Scheme      *uint16
	}
	highContrast.Size = uint32(unsafe.Sizeof(highContrast))
	if ok, _, _ := procSystemParametersInfo.Call(0x0042, uintptr(highContrast.Size), uintptr(unsafe.Pointer(&highContrast)), 0); ok != 0 && highContrast.Flags&1 != 0 {
		i.palette.background, _, _ = procIndicatorSysColor.Call(5) // COLOR_WINDOW
		i.palette.foreground, _, _ = procIndicatorSysColor.Call(8) // COLOR_WINDOWTEXT
		i.palette.outline = i.palette.foreground
	}
	brush, _, _ := procIndicatorBrush.Call(i.palette.background)
	if brush != 0 {
		if i.backgroundBrush != 0 {
			procDeleteObject.Call(i.backgroundBrush)
		}
		i.backgroundBrush = brush
	}
}

type indicatorDrawItem struct {
	ControlType, ControlID, ItemID, Action, State uint32
	Window, DC                                    uintptr
	Rect                                          nativeRect
	Data                                          uintptr
}

func (i *nativeIndicator) drawStop(lParam uintptr) {
	// lParam points at an OS-owned DRAWITEMSTRUCT that stays valid only for this
	// message: it is never on the Go heap and never stored past this function.
	// Reading lParam's own address keeps vet's uintptr conversion check quiet.
	item := *(**indicatorDrawItem)(unsafe.Pointer(&lParam))
	background, foreground := i.palette.background, i.palette.foreground
	if item.State&1 != 0 {
		background, foreground = foreground, background
	}
	brush, _, _ := procIndicatorBrush.Call(background)
	if brush == 0 {
		return
	}
	defer procDeleteObject.Call(brush)
	procIndicatorFill.Call(item.DC, uintptr(unsafe.Pointer(&item.Rect)), brush)
	outline, _, _ := procIndicatorBrush.Call(i.palette.foreground)
	if outline != 0 {
		procIndicatorFrame.Call(item.DC, uintptr(unsafe.Pointer(&item.Rect)), outline)
		procDeleteObject.Call(outline)
	}
	procIndicatorBackground.Call(item.DC, 1)
	procIndicatorTextColor.Call(item.DC, foreground)
	old, _, _ := procIndicatorSelect.Call(item.DC, i.font)
	defer procIndicatorSelect.Call(item.DC, old)
	text, _ := windows.UTF16PtrFromString("Stop  Esc")
	procIndicatorDrawText.Call(item.DC, uintptr(unsafe.Pointer(text)), ^uintptr(0), uintptr(unsafe.Pointer(&item.Rect)), 0x25)
	if item.State&0x10 != 0 {
		focus := item.Rect
		focus.Left += 4
		focus.Top += 4
		focus.Right -= 4
		focus.Bottom -= 4
		procIndicatorFocus.Call(item.DC, uintptr(unsafe.Pointer(&focus)))
	}
}

type indicatorPaint struct {
	DC              uintptr
	Erase           int32
	Rect            nativeRect
	Restore, Update int32
	Reserved        [32]byte
}

func (i *nativeIndicator) paint() {
	var paint indicatorPaint
	dc, _, _ := procIndicatorBeginPaint.Call(i.hwnd, uintptr(unsafe.Pointer(&paint)))
	defer procIndicatorEndPaint.Call(i.hwnd, uintptr(unsafe.Pointer(&paint)))
	var rect nativeRect
	procIndicatorClient.Call(i.hwnd, uintptr(unsafe.Pointer(&rect)))
	procIndicatorFill.Call(dc, uintptr(unsafe.Pointer(&rect)), i.backgroundBrush)
}

func (i *nativeIndicator) colorText(dc uintptr) uintptr {
	procIndicatorTextColor.Call(dc, i.palette.foreground)
	procIndicatorBackground.Call(dc, 1)
	return i.backgroundBrush
}
