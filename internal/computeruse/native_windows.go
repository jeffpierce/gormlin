//go:build windows && cgo

package computeruse

/*
#cgo LDFLAGS: -luser32 -lgdi32 -lole32 -loleaut32 -luuid
#define COBJMACROS
#include <windows.h>
#include <ole2.h>
#include <uiautomationclient.h>
#include <stdlib.h>
#include "native_win.h"
*/
import "C"

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"
)

// ExecuteNative runs one request on a COM MTA thread. The caller is responsible
// for invoking it in the short-lived, contained helper process.
func ExecuteNative(req Request) Response {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if nativeNeedsDesktop(req.Action) && C.cu_input_desktop_available() == 0 {
		return Response{Cause: "input_desktop_unavailable"}
	}
	if hr := C.cu_init(); hr < 0 {
		return Response{Cause: fmt.Sprintf("com_initialize_failed:0x%x", uint32(hr))}
	}
	defer C.cu_uninit()
	switch req.Action {
	case "windows":
		return nativeListWindows()
	case "inspect":
		return nativeInspect(req)
	case "screenshot":
		return nativeScreenshot(req.WindowID)
	case "window_rect":
		return nativeValidate(req.WindowID)
	case "window_minimize", "window_maximize", "window_restore", "window_move", "window_resize":
		return FinishWindowAction(req, nativeWindowAction(req))
	case "invoke", "set_value", "toggle", "select", "expand", "collapse", "scroll_into_view", "focus":
		return nativeUIA(req)
	case "scroll":
		if req.ElementID != "" {
			return nativeUIA(req)
		}
		return nativeInput(req)
	case "activate":
		return nativeInput(req)
	case "move", "click", "double_click", "right_click", "drag", "type_text", "key", "release_input":
		return nativeInput(req)
	case "launch":
		if !filepathIsAbs(req.Executable) {
			return Response{Cause: "executable_must_be_absolute"}
		}
		return Response{Cause: "launch_not_supported"}
	default:
		return Response{Cause: "unsupported_action"}
	}
}

func NativeAvailable() bool { return true }

func nativeNeedsDesktop(action string) bool {
	switch action {
	case "windows", "inspect", "screenshot", "window_rect", "window_minimize", "window_maximize", "window_restore", "window_move", "window_resize", "invoke", "set_value", "toggle", "select", "expand", "collapse", "scroll_into_view", "focus", "activate", "scroll", "move", "click", "double_click", "right_click", "drag", "type_text", "key":
		return true
	default:
		return false
	}
}

func filepathIsAbs(s string) bool {
	return len(s) > 2 && ((s[1] == ':' && (s[2] == '\\' || s[2] == '/')) || strings.HasPrefix(s, `\\`))
}

func nativeListWindows() Response {
	const cap = 256
	buf := make([]C.CUWindow, cap)
	var count, truncated C.int
	if C.cu_windows(&buf[0], cap, &count, &truncated) == 0 {
		return Response{Cause: "window_enumeration_failed"}
	}
	out := make([]Window, 0, int(count))
	textTruncated := false
	for _, w := range buf[:int(count)] {
		out = append(out, windowFromC(&w))
		textTruncated = textTruncated || w.text_truncated != 0
	}
	return Response{OK: true, Windows: out, Truncated: truncated != 0 || textTruncated}
}

func nativeInspect(req Request) Response {
	limit := req.MaxNodes
	if limit == 0 {
		limit = 300
	}
	if limit < 1 || limit > 600 {
		return Response{Cause: "max_nodes_out_of_range"}
	}
	buf := make([]C.CUElement, limit)
	var count, truncated C.int
	cause := make([]C.char, 256)
	id, freeID := nativeCString(req.WindowID)
	defer freeID()
	if C.cu_inspect(id, C.int(limit), &buf[0], &count, &truncated, &cause[0], C.size_t(len(cause))) == 0 {
		return Response{Cause: goString(&cause[0], "uia_inspect_failed")}
	}
	elements := make([]Element, 0, int(count))
	textTruncated := false
	for _, e := range buf[:int(count)] {
		patterns := strings.FieldsFunc(C.GoString(&e.patterns[0]), func(r rune) bool { return r == ',' })
		textTruncated = textTruncated || e.text_truncated != 0
		elements = append(elements, Element{ID: C.GoString(&e.id[0]), ParentID: C.GoString(&e.parent_id[0]), Name: C.GoString(&e.name[0]), Role: C.GoString(&e.role[0]), AutomationID: C.GoString(&e.automation_id[0]), ClassName: C.GoString(&e.class_name[0]), Value: C.GoString(&e.value[0]), Patterns: patterns, Bounds: Rect{X: int(e.x), Y: int(e.y), Width: int(e.width), Height: int(e.height)}, Enabled: e.enabled != 0, Focused: e.focused != 0, Offscreen: e.offscreen != 0, Password: e.password != 0, ToggleState: C.GoString(&e.toggle_state[0]), Selected: nativeOptionalBool(e.has_selected, e.selected), ExpandState: C.GoString(&e.expand_state[0]), ReadOnly: nativeOptionalBool(e.has_read_only, e.read_only)})
	}
	textTarget := req.ElementID
	if textTarget == "" {
		textTarget = nativeDefaultTextTarget(elements)
	}
	var textOut string
	var textValueTruncated bool
	if textTarget != "" {
		textOut, textValueTruncated = nativeInspectText(req.WindowID, textTarget)
	}
	w := nativeValidate(req.WindowID)
	if !w.OK {
		return w
	}
	return Response{OK: true, Window: w.Window, Elements: elements, Text: textOut, Truncated: truncated != 0 || textTruncated || textValueTruncated || w.Truncated}
}

func nativeOptionalBool(present, value C.int) *bool {
	if present == 0 {
		return nil
	}
	b := value != 0
	return &b
}

func nativeInspectText(windowID, elementID string) (string, bool) {
	window, freeWindow := nativeCString(windowID)
	defer freeWindow()
	element, freeElement := nativeCString(elementID)
	defer freeElement()
	buffer := make([]C.char, 32768)
	var truncated C.int
	if C.cu_inspect_text(window, element, &buffer[0], C.size_t(len(buffer)), &truncated) == 0 {
		return "", false
	}
	return C.GoString(&buffer[0]), truncated != 0
}

func nativeScreenshot(id string) Response {
	var pixels *C.uchar
	var width, height C.int
	var cw C.CUWindow
	cause := make([]C.char, 256)
	cid, freeID := nativeCString(id)
	defer freeID()
	if C.cu_screenshot(cid, &pixels, &width, &height, &cw, &cause[0], C.size_t(len(cause))) == 0 {
		return Response{Cause: goString(&cause[0], "screenshot_failed")}
	}
	defer C.cu_free(unsafe.Pointer(pixels))
	img := image.NewRGBA(image.Rect(0, 0, int(width), int(height)))
	copy(img.Pix, unsafe.Slice((*byte)(unsafe.Pointer(pixels)), len(img.Pix)))
	for i := 0; i+3 < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+2] = img.Pix[i+2], img.Pix[i]
		img.Pix[i+3] = 0xff
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return Response{Cause: "png_encode_failed"}
	}
	w := windowFromC(&cw)
	return Response{OK: true, Window: &w, Screenshot: buf.Bytes(), Truncated: cw.text_truncated != 0}
}

func nativeUIA(req Request) Response {
	wtext, cause := nativeWideText(req.Text)
	if cause != "" {
		return Response{Cause: cause}
	}
	var p *C.wchar_t
	if len(wtext) > 0 {
		p = (*C.wchar_t)(unsafe.Pointer(&wtext[0]))
	}
	causeBuf := make([]C.char, 256)
	ids, freeID := nativeCString(req.WindowID)
	defer freeID()
	eid, freeElement := nativeCString(req.ElementID)
	defer freeElement()
	action, freeAction := nativeCString(req.Action)
	defer freeAction()
	var possible C.int
	if C.cu_uia_action(ids, eid, action, p, C.int(req.DeltaX), C.int(req.DeltaY), &possible, &causeBuf[0], C.size_t(len(causeBuf))) == 0 {
		return Response{Cause: goString(&causeBuf[0], "uia_pattern_unavailable"), EffectPossible: possible != 0}
	}
	return Response{OK: true, EffectPossible: true, ObservationID: req.ObservationID}
}

func nativeInput(req Request) Response {
	if req.Action == "release_input" {
		return nativeReleaseInput(req)
	}
	if req.Action != "activate" && req.Action != "release_input" && req.ExpectedBounds == nil {
		return Response{Cause: "expected_bounds_required"}
	}
	var rect C.RECT
	var p *C.RECT
	if req.ExpectedBounds != nil {
		b := req.ExpectedBounds
		rect = C.RECT{left: C.LONG(b.X), top: C.LONG(b.Y), right: C.LONG(b.X + b.Width), bottom: C.LONG(b.Y + b.Height)}
		p = &rect
	}
	var possible C.int
	wtext, textCause := nativeWideText(req.Text)
	if textCause != "" {
		return Response{Cause: textCause}
	}
	var wp *C.wchar_t
	if len(wtext) > 0 {
		wp = (*C.wchar_t)(unsafe.Pointer(&wtext[0]))
	}
	cause := make([]C.char, 256)
	id, freeID := nativeCString(req.WindowID)
	defer freeID()
	action, freeAction := nativeCString(req.Action)
	defer freeAction()
	key, freeKey := nativeCString(req.Key)
	defer freeKey()
	button, freeButton := nativeCString(req.Button)
	defer freeButton()
	if C.cu_input(id, p, action, key, button, C.int(req.X), C.int(req.Y), C.int(req.ToX), C.int(req.ToY), C.int(req.DeltaX), C.int(req.DeltaY), wp, &possible, &cause[0], C.size_t(len(cause))) == 0 {
		return Response{Cause: goString(&cause[0], "input_failed"), EffectPossible: possible != 0, ForegroundWindow: nativeForegroundWindow()}
	}
	return Response{OK: true, EffectPossible: true}
}

// nativeWindowAction performs one window_* change and returns the window as
// read back; FinishWindowAction judges it against the request.
func nativeWindowAction(req Request) Response {
	if req.ExpectedBounds == nil {
		return Response{Cause: "expected_bounds_required"}
	}
	b := req.ExpectedBounds
	expected := C.RECT{left: C.LONG(b.X), top: C.LONG(b.Y), right: C.LONG(b.X + b.Width), bottom: C.LONG(b.Y + b.Height)}
	id, freeID := nativeCString(req.WindowID)
	defer freeID()
	action, freeAction := nativeCString(req.Action)
	defer freeAction()
	var after C.CUWindow
	var possible C.int
	cause := make([]C.char, 256)
	if C.cu_window_manage(id, action, C.int(req.X), C.int(req.Y), C.int(req.Width), C.int(req.Height), &expected, &after, &possible, &cause[0], C.size_t(len(cause))) == 0 {
		return Response{Cause: goString(&cause[0], "window_action_failed"), EffectPossible: possible != 0}
	}
	w := windowFromC(&after)
	return Response{OK: true, EffectPossible: true, Window: &w, Truncated: after.text_truncated != 0}
}

func nativeForegroundWindow() *Window {
	var foreground C.CUWindow
	if C.cu_foreground_window(&foreground) == 0 {
		return nil
	}
	w := windowFromC(&foreground)
	return &w
}

func nativeValidate(id string) Response {
	var w C.CUWindow
	cid, freeID := nativeCString(id)
	defer freeID()
	if C.cu_validate_window(cid, &w) == 0 {
		return Response{Cause: "window_stale_or_invalid"}
	}
	v := windowFromC(&w)
	return Response{OK: true, Window: &v, Truncated: w.text_truncated != 0}
}

func nativeWideText(text string) ([]uint16, string) {
	if strings.IndexByte(text, 0) >= 0 {
		return nil, "text_contains_nul"
	}
	encoded := utf16.Encode([]rune(text))
	if len(encoded) > 8192 {
		return nil, "text_too_long"
	}
	return append(encoded, 0), ""
}
func windowFromC(w *C.CUWindow) Window {
	return Window{State: C.GoString(&w.state[0]), ID: C.GoString(&w.id[0]), Title: C.GoString(&w.title[0]), App: C.GoString(&w.app[0]), ProcessID: uint32(w.pid), Bounds: Rect{X: int(w.x), Y: int(w.y), Width: int(w.width), Height: int(w.height)}}
}
func nativeCString(s string) (*C.char, func()) {
	p := C.CString(s)
	return p, func() { C.free(unsafe.Pointer(p)) }
}
func goString(p *C.char, fallback string) string {
	s := C.GoString(p)
	if s == "" {
		return fallback
	}
	return s
}
