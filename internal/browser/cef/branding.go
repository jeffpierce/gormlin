//go:build windows || darwin || linux

package cef

/*
#include "include/cef_version.h"
*/
import "C"

import (
	"strconv"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/assets"
	"golang.org/x/net/http/httpguts"
)

//export goCefBrowserProduct
func goCefBrowserProduct(out *C.ushort, capacity C.int, nameStatus C.int) C.int {
	product := "Chrome/" + strconv.Itoa(C.CHROME_VERSION_MAJOR) + ".0.0.0 Gormlin/" + assets.BuildVersion
	units := utf16Units(product)
	userAgentCause := ""
	if !httpguts.ValidHeaderFieldName(assets.BuildVersion) || len(units) > int(capacity) {
		userAgentCause = "invalid_build_version"
		product = ""
		units = nil
	}
	nameCause := ""
	switch nameStatus {
	case 0:
		nameCause = "cef_product_name_resource_unavailable"
	case -1:
		nameCause = "cef_resource_handler_allocation_failed"
	}
	if h := getActiveHost(); h != nil {
		h.log.Info("cef.browser.branding", "module", moduleBrowser,
			"product_name", "Gormlin Chromium", "localized_name", nameStatus > 0,
			"name_cause", nameCause, "user_agent_product", product, "user_agent_cause", userAgentCause)
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(out)), int(capacity)), units)
	return C.int(len(units))
}
