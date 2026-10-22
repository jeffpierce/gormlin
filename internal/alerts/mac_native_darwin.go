//go:build darwin && cgo

package alerts

/*
#cgo CFLAGS: -fblocks
#cgo LDFLAGS: -framework AppKit -framework UserNotifications
#include <stdlib.h>
int gormlin_alerts_mac_bundled(void);
int gormlin_alerts_mac_has_app(void);
int gormlin_alerts_mac_install_delegate(void);
void gormlin_alerts_mac_start(void);
void gormlin_alerts_mac_refresh(void);
int gormlin_alerts_mac_post(const char* identifier, const char* title, const char* body,
                            const char* thread, const char* activation, int request_id);
int gormlin_alerts_mac_set_badge(const char* label, int sequence);
*/
import "C"

import "unsafe"

// Thin cgo boundary for notify_mac_darwin.m. All state and policy live in
// mac_notify_state_darwin.go; nothing here retains a C pointer.

func macBundled() bool         { return C.gormlin_alerts_mac_bundled() != 0 }
func macHasApp() bool          { return C.gormlin_alerts_mac_has_app() != 0 }
func macInstallDelegate() bool { return C.gormlin_alerts_mac_install_delegate() != 0 }
func macStart()                { C.gormlin_alerts_mac_start() }
func macRefresh()              { C.gormlin_alerts_mac_refresh() }

func macPost(identifier, title, body, thread, activation string, requestID int32) bool {
	values := []*C.char{C.CString(identifier), C.CString(title), C.CString(body),
		C.CString(thread), C.CString(activation)}
	defer func() {
		for _, value := range values {
			C.free(unsafe.Pointer(value))
		}
	}()
	return C.gormlin_alerts_mac_post(values[0], values[1], values[2], values[3], values[4], C.int(requestID)) != 0
}

func macSetBadge(label string, sequence int32) bool {
	text := C.CString(label)
	defer C.free(unsafe.Pointer(text))
	return C.gormlin_alerts_mac_set_badge(text, C.int(sequence)) != 0
}

func macText(text *C.char) string {
	if text == nil {
		return ""
	}
	return C.GoString(text)
}

//export goAlertsMacSettings
func goAlertsMacSettings(authorization, alert, badge, style, center C.int) {
	macNotifications.observeSettings(macSettings{authorization: int(authorization),
		alert: int(alert), badge: int(badge), style: int(style), center: int(center)})
}

//export goAlertsMacAuthorization
func goAlertsMacAuthorization(granted C.int, code C.long, text *C.char) {
	macNotifications.observeAuthorization(granted != 0, int64(code), macText(text))
}

//export goAlertsMacPosted
func goAlertsMacPosted(requestID C.int, code C.long, text *C.char) {
	macNotifications.observePosted(int32(requestID), int64(code), macText(text))
}

//export goAlertsMacActivated
func goAlertsMacActivated(activation *C.char) {
	deliverNativeActivation(macText(activation), macNotifications.logger())
}

//export goAlertsMacBadgeApplied
func goAlertsMacBadgeApplied(sequence C.int, applied C.int) {
	macNotifications.observeBadge(int32(sequence), applied != 0)
}
