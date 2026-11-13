//go:build darwin && cgo

package applink

// macOS: NSWorkspace URLForApplicationToOpenURL: names the application that
// opens a scheme, and openURL: hands a URL to it (os_darwin.m).
//
// https://developer.apple.com/documentation/appkit/nsworkspace/urlforapplication(toopen:)
// https://developer.apple.com/documentation/appkit/nsworkspace/openurl(_:)

/*
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
char* gormlin_applink_handler(const char* scheme);
int gormlin_applink_open(const char* url);
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// handler returns the name of the application macOS opens scheme with.
func handler(scheme string) (app string, found bool, err error) {
	cs := C.CString(scheme)
	defer C.free(unsafe.Pointer(cs))
	name := C.gormlin_applink_handler(cs)
	if name == nil {
		return "", false, nil
	}
	defer C.free(unsafe.Pointer(name))
	app = C.GoString(name)
	if app == "" {
		return "", false, fmt.Errorf("applink: empty application name for %q", scheme)
	}
	return app, true, nil
}

// open hands rawURL to the application macOS opens it with.
func open(rawURL string) error {
	cs := C.CString(rawURL)
	defer C.free(unsafe.Pointer(cs))
	if C.gormlin_applink_open(cs) == 0 {
		return fmt.Errorf("applink: NSWorkspace refused to open the URL")
	}
	return nil
}
