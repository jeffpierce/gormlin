//go:build darwin

package nativealert

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <CoreFoundation/CFUserNotification.h>
#include <stdlib.h>

static SInt32 gormlinAlert(const char *title, const char *body) {
	CFStringRef titleString = CFStringCreateWithCString(kCFAllocatorDefault, title, kCFStringEncodingUTF8);
	CFStringRef bodyString = CFStringCreateWithCString(kCFAllocatorDefault, body, kCFStringEncodingUTF8);
	if (titleString == NULL || bodyString == NULL) {
		if (titleString != NULL) CFRelease(titleString);
		if (bodyString != NULL) CFRelease(bodyString);
		return -1;
	}
	CFOptionFlags response = 0;
	SInt32 result = CFUserNotificationDisplayAlert(0, kCFUserNotificationStopAlertLevel,
		NULL, NULL, NULL, titleString, bodyString, CFSTR("Quit"), NULL, NULL, &response);
	CFRelease(titleString);
	CFRelease(bodyString);
	return result;
}
*/
import "C"

import "unsafe"

func showNative(alert Alert) error {
	title := C.CString(alert.Title)
	defer C.free(unsafe.Pointer(title))
	body := C.CString(alert.Body)
	defer C.free(unsafe.Pointer(body))
	if C.gormlinAlert(title, body) != 0 {
		return ErrDisplay
	}
	return nil
}
