//go:build windows || darwin || linux

package cef

import "C"

import (
	"strings"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/assets"
	"golang.org/x/net/http/httpguts"
)

//export goCefBrandingVersion
func goCefBrandingVersion(out *C.ushort, capacity C.int) C.int {
	if !httpguts.ValidHeaderFieldName(assets.BuildVersion) || len(assets.BuildVersion) > int(capacity) {
		return 0
	}
	units := utf16Units(assets.BuildVersion)
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(out)), int(capacity)), units)
	return C.int(len(units))
}

//export goCefBrowserBranding
func goCefBrowserBranding(userAgentRaw, brandsRaw *C.char, nameStatus, versionLength C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	userAgent, brands := C.GoString(userAgentRaw), C.GoString(brandsRaw)
	cause := ""
	switch {
	case userAgentRaw == nil:
		cause = "cef_branding_snapshot_unavailable"
	case versionLength == 0:
		cause = "invalid_build_version"
	case !strings.HasSuffix(userAgent, "Safari/537.36 Gormlin/"+assets.BuildVersion):
		cause = "cef_user_agent_suffix_missing"
	case !strings.Contains(brands, `"Gormlin Chromium"`):
		cause = "cef_client_hint_brand_missing"
	}
	nameCause := ""
	switch nameStatus {
	case 0:
		nameCause = "cef_product_name_resource_unavailable"
	case -1:
		nameCause = "cef_resource_handler_allocation_failed"
	}
	h.log.Info("cef.browser.branding", "module", moduleBrowser,
		"product_name", "Gormlin Chromium", "localized_name", nameStatus > 0, "name_cause", nameCause,
		"user_agent", userAgent, "brands", brands, "cause", cause)
}
