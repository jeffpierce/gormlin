//go:build windows || darwin || linux

package cef

import (
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/assets"
)

import "C"

var brandingBuildVersion = assets.BuildVersion

// goCefBrandBuildVersion hands shim_branding.c the build for CEF's
// user_agent_product. An empty or oversized build leaves Chromium's own
// product token in place; goCefBrandProduct then never reports one.
//
//export goCefBrandBuildVersion
func goCefBrandBuildVersion(dest *C.char, capacity C.int) C.int {
	build := brandingBuildVersion
	if len(build) == 0 || len(build) >= int(capacity) {
		return 0
	}
	buffer := unsafe.Slice((*byte)(unsafe.Pointer(dest)), int(capacity))
	copy(buffer, build)
	buffer[len(build)] = 0
	return 1
}

//export goCefBrandProduct
func goCefBrandProduct(value *C.char) {
	if h := getActiveHost(); h != nil {
		h.log.Info("browser user agent configured", "module", moduleBrowser,
			"user_agent_product", C.GoString(value), "source", "cef_settings.user_agent_product")
	}
}
