//go:build windows

package computeruse

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wsPopup            = 0x80000000
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsTabStop          = 0x00010000
	wsExTopmost        = 0x00000008
	wsExToolWindow     = 0x00000080
	ssLeft             = 0x00000000
	wmClose            = 0x0010
	wmCommand          = 0x0111
	wmDisplayChange    = 0x007e
	wmDpiChanged       = 0x02e0
	wmSetFont          = 0x0030
	swShowNoActivate   = 4
	positionNoSize     = 0x0001
	positionNoMove     = 0x0002
	positionNoActivate = 0x0010
	positionShow       = 0x0040
	buttonID           = 7001
)

type nativeRect struct{ Left, Top, Right, Bottom int32 }
type nativeMessage struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   struct{ X, Y int32 }
	Private uint32
}
type nativeWndClass struct {
	Size        uint32
	Style       uint32
	WndProc     uintptr
	ClassExtra  int32
	WindowExtra int32
	Instance    uintptr
	Icon        uintptr
	Cursor      uintptr
	Background  uintptr
	MenuName    *uint16
	ClassName   *uint16
	SmallIcon   uintptr
}

var (
	user32                   = windows.NewLazySystemDLL("user32.dll")
	gdi32                    = windows.NewLazySystemDLL("gdi32.dll")
	procRegisterClass        = user32.NewProc("RegisterClassExW")
	procCreateWindow         = user32.NewProc("CreateWindowExW")
	procDefWindowProc        = user32.NewProc("DefWindowProcW")
	procGetMessage           = user32.NewProc("GetMessageW")
	procTranslateMessage     = user32.NewProc("TranslateMessage")
	procDispatchMessage      = user32.NewProc("DispatchMessageW")
	procSetWindowText        = user32.NewProc("SetWindowTextW")
	procSetWindowPos         = user32.NewProc("SetWindowPos")
	procShowWindow           = user32.NewProc("ShowWindow")
	procUpdateWindow         = user32.NewProc("UpdateWindow")
	procDestroyWindow        = user32.NewProc("DestroyWindow")
	procPostThreadMessage    = user32.NewProc("PostThreadMessageW")
	procGetCurrentThreadID   = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentThreadId")
	procGetModuleHandle      = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
	procCreateFont           = gdi32.NewProc("CreateFontW")
	procDeleteObject         = gdi32.NewProc("DeleteObject")
	procSendMessage          = user32.NewProc("SendMessageW")
	procSystemParametersInfo = user32.NewProc("SystemParametersInfoW")
	procMessageBeep          = user32.NewProc("MessageBeep")
	windowClassOnce          sync.Once
	windowClassErr           error
	windowProc               = windows.NewCallback(nativeWindowProc)
	nativeWindows            sync.Map
)

func currentThreadID() uint32 { id, _, _ := procGetCurrentThreadID.Call(); return uint32(id) }
func postThreadMessage(threadID uint32, message uint32, wParam, lParam uintptr) bool {
	result, _, _ := procPostThreadMessage.Call(uintptr(threadID), uintptr(message), wParam, lParam)
	return result != 0
}

func messageBeep(kind uintptr) { procMessageBeep.Call(kind) }

func (i *nativeIndicator) raiseTopmost() bool {
	result, _, _ := procSetWindowPos.Call(i.hwnd, ^uintptr(0), 0, 0, 0, 0, positionNoMove|positionNoSize|positionNoActivate|positionShow)
	return result != 0
}

func (i *nativeIndicator) createWindow() error {
	windowClassOnce.Do(registerIndicatorClass)
	if windowClassErr != nil {
		return windowClassErr
	}
	i.setPalette()
	className, _ := windows.UTF16PtrFromString(indicatorClassName)
	windowName, _ := windows.UTF16PtrFromString("Gormlin computer use")
	instance, _, _ := procGetModuleHandle.Call(0)
	hwnd, _, err := procCreateWindow.Call(
		wsExTopmost|wsExToolWindow, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(windowName)),
		wsPopup, 0, 0, 560, 68, 0, 0, instance, 0,
	)
	if hwnd == 0 {
		i.destroyWindow()
		return err
	}
	i.hwnd = hwnd
	nativeWindows.Store(hwnd, i)
	textClass, _ := windows.UTF16PtrFromString("STATIC")
	textStyle, _ := windows.UTF16PtrFromString("")
	text, _, textErr := procCreateWindow.Call(0, uintptr(unsafe.Pointer(textClass)), uintptr(unsafe.Pointer(textStyle)), wsChild|wsVisible|ssLeft, 20, 16, 520, 132, hwnd, 0, instance, 0)
	if text == 0 {
		i.destroyWindow()
		return textErr
	}
	i.text = text
	detail, _, detailErr := procCreateWindow.Call(0, uintptr(unsafe.Pointer(textClass)), uintptr(unsafe.Pointer(textStyle)), wsChild|wsVisible|ssLeft|0x4000, 18, 36, 404, 20, hwnd, 0, instance, 0)
	if detail == 0 {
		i.destroyWindow()
		return detailErr
	}
	i.detail = detail
	buttonClass, _ := windows.UTF16PtrFromString("BUTTON")
	buttonTitle, _ := windows.UTF16PtrFromString("Stop (Esc)")
	button, _, buttonErr := procCreateWindow.Call(0, uintptr(unsafe.Pointer(buttonClass)), uintptr(unsafe.Pointer(buttonTitle)), wsChild|wsVisible|wsTabStop|0x000b, 434, 12, 108, 44, hwnd, buttonID, instance, 0)
	if button == 0 {
		i.destroyWindow()
		return buttonErr
	}
	i.button = button
	dpi, _, _ := procIndicatorDPI.Call(hwnd)
	i.setFont(uint32(dpi))
	i.position(uint32(dpi))
	return nil
}

func registerIndicatorClass() {
	className, _ := windows.UTF16PtrFromString(indicatorClassName)
	instance, _, _ := procGetModuleHandle.Call(0)
	class := nativeWndClass{Size: uint32(unsafe.Sizeof(nativeWndClass{})), WndProc: windowProc, Instance: instance, ClassName: className}
	atom, _, err := procRegisterClass.Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		windowClassErr = err
	}
}

func (i *nativeIndicator) applyState(state State) (bool, error) {
	if ignoreIndicatorState(i.state, state) {
		return false, nil
	}
	mode := "UI automation"
	if isPointerMode(state.Mode) {
		mode = "Mouse and keyboard"
	}
	content := "Gormlin is using your computer"
	if state.Status == "stopping" {
		content = "Gormlin is releasing your computer"
	}
	value, _ := windows.UTF16PtrFromString(content)
	result, _, err := procSetWindowText.Call(i.text, uintptr(unsafe.Pointer(value)))
	if result == 0 {
		if err == nil || err == windows.ERROR_SUCCESS {
			return false, fmt.Errorf("set indicator text failed")
		}
		return false, fmt.Errorf("set indicator text: %w", err)
	}
	target := cleanIndicatorText(state.Target, 80)
	if target == "" {
		target = "No target selected"
	}
	detail, _ := windows.UTF16PtrFromString(mode + " · " + target)
	if result, _, err := procSetWindowText.Call(i.detail, uintptr(unsafe.Pointer(detail))); result == 0 {
		return false, fmt.Errorf("set indicator target: %w", err)
	}
	accessible, _ := windows.UTF16PtrFromString(content + "; " + cleanIndicatorText(state.Owner.AgentID, 100) + "; " + mode + "; " + target + "; Stop or Escape")
	procSetWindowText.Call(i.hwnd, uintptr(unsafe.Pointer(accessible)))
	i.state = state
	if i.hwnd != 0 {
		procUpdateWindow.Call(i.text)
		procUpdateWindow.Call(i.hwnd)
	}
	return true, nil
}

func ignoreIndicatorState(current, next State) bool {
	if next.Generation < current.Generation {
		return true
	}
	return next.Generation == current.Generation && next.Status == "active" &&
		(current.Status == "stopping" || current.Status == "stopped" || current.Status == "failed")
}

func isPointerMode(mode string) bool {
	mode = strings.ToLower(strings.TrimSpace(mode))
	return mode == "pointer" || mode == "pointer_control" || mode == "control"
}

func cleanIndicatorText(value string, limit int) string {
	value = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	if len([]rune(value)) > limit {
		value = string([]rune(value)[:limit])
	}
	return value
}

func nativeWindowProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	value, ok := nativeWindows.Load(hwnd)
	if !ok {
		result, _, _ := procDefWindowProc.Call(hwnd, uintptr(message), wParam, lParam)
		return result
	}
	i := value.(*nativeIndicator)
	switch message {
	case 0x000f: // WM_PAINT
		i.paint()
		return 0
	case 0x0014: // WM_ERASEBKGND
		var rect nativeRect
		procIndicatorClient.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
		procIndicatorFill.Call(wParam, uintptr(unsafe.Pointer(&rect)), i.backgroundBrush)
		return 1
	case 0x0138: // WM_CTLCOLORSTATIC
		return i.colorText(wParam)
	case 0x002b: // WM_DRAWITEM; native button keeps its UIA and keyboard behavior.
		if wParam == buttonID {
			i.drawStop(lParam)
			return 1
		}
	case 0x001a: // WM_SETTINGCHANGE (including high contrast)
		i.setPalette()
		procIndicatorInvalidate.Call(hwnd, 0, 1)
	case wmClose:
		i.requestStop("operator_stop")
		return 0
	case 0x0002: // WM_DESTROY outside the indicator's own cleanup means Stop vanished.
		if !i.closing {
			i.requestStop("indicator_unavailable")
		}
	case wmCommand:
		if wParam&0xffff == buttonID {
			i.requestStop("operator_stop")
			return 0
		}
	case wmDisplayChange:
		i.position(i.dpi)
	case wmDpiChanged:
		dpi := uint32(wParam & 0xffff)
		i.setFont(dpi)
		i.position(dpi)
	}
	result, _, _ := procDefWindowProc.Call(hwnd, uintptr(message), wParam, lParam)
	return result
}

func (i *nativeIndicator) destroyWindow() {
	if i.hwnd != 0 {
		i.closing = true
		nativeWindows.Delete(i.hwnd)
		procDestroyWindow.Call(i.hwnd)
		i.hwnd = 0
	}
	if i.font != 0 {
		procDeleteObject.Call(i.font)
		i.font = 0
	}
	if i.detailFont != 0 {
		procDeleteObject.Call(i.detailFont)
		i.detailFont = 0
	}
	if i.backgroundBrush != 0 {
		procDeleteObject.Call(i.backgroundBrush)
		i.backgroundBrush = 0
	}
}
