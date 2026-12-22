//go:build windows || darwin || linux

package cef

/*
#include <stdint.h>
*/
import "C"

//export goCefSecureSurfaceReceipt
func goCefSecureSurfaceReceipt(surface, cause, effect *C.char, generation C.uint64_t, browserID, nativeError C.int) {
	if h := getActiveHost(); h != nil {
		h.log.Info("browser.secure.surface", "module", "browser", "receipt", true,
			"surface", C.GoString(surface), "cause", C.GoString(cause), "effect", C.GoString(effect),
			"generation", uint64(generation), "browser_id", int(browserID), "native_error", int(nativeError))
	}
}
