//go:build windows

package cef

/*
int shim_input_trace_target(unsigned long long native, int* handle_out);
unsigned int shim_input_trace_ticks(void);
*/
import "C"

import "time"

// windowsInputKind classifies the queued Win32 messages the input-route
// receipts follow: mouse buttons, keys and wheel. Moves, WM_CHAR (made by
// TranslateMessage) and non-client clicks are not followed.
func windowsInputKind(message uint32) inputKind {
	switch message {
	case 0x0201, 0x0203, 0x0204, 0x0206, 0x0207, 0x0209, 0x020B, 0x020D: // L/R/M/X BUTTONDOWN, DBLCLK
		return inputMouseDown
	case 0x0202, 0x0205, 0x0208, 0x020C: // L/R/M/X BUTTONUP
		return inputMouseUp
	case 0x0100, 0x0104: // WM_KEYDOWN, WM_SYSKEYDOWN
		return inputKeyDown
	case 0x0101, 0x0105: // WM_KEYUP, WM_SYSKEYUP
		return inputKeyUp
	case 0x020A, 0x020E: // WM_MOUSEWHEEL, WM_MOUSEHWHEEL
		return inputWheel
	}
	return 0
}

// traceWindowsInput opens the input-route record for one message PeekMessage
// just removed, before TranslateMessage/DispatchMessage. It returns the
// correlation id to hand once dispatch returns, or 0 for other messages.
func traceWindowsInput(msg *nativeMessage) uint64 {
	kind := windowsInputKind(msg.message)
	if kind == 0 {
		return 0
	}
	now := time.Now()
	// MSG.time is the GetTickCount value when the OS queued the message.
	osQueue := time.Duration(uint32(C.shim_input_trace_ticks())-msg.timestamp) * time.Millisecond
	if msg.timestamp == 0 || osQueue > time.Hour {
		osQueue = -1 // a synthesized message without a usable queue time
	}
	var handle C.int
	role := C.shim_input_trace_target(C.ulonglong(msg.hwnd), &handle)
	return inputTrace.dequeued(now, kind, osQueue,
		inputTarget{role: uint8(role), handle: int32(handle), native: uint64(msg.hwnd)})
}
