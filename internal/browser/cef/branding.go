//go:build windows || darwin || linux

package cef

import (
	"strings"
	"sync"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/assets"
)

import "C"

var brandingBuildVersion = assets.BuildVersion
var brandingFullOverride bool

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

//export goCefBrandFullOverride
func goCefBrandFullOverride() C.int {
	if brandingFullOverride {
		return 1
	}
	return 0
}

//export goCefBrandUserAgent
func goCefBrandUserAgent(value *C.char, fullOverride C.int) {
	if h := getActiveHost(); h != nil {
		ua := C.GoString(value)
		if fullOverride != 0 {
			h.log.Info("browser user agent configured", "module", moduleBrowser,
				"user_agent", ua, "source", "cef_settings.user_agent")
			return
		}
		h.log.Info("browser user agent configured", "module", moduleBrowser,
			"user_agent", strings.TrimSuffix(ua, " Gormlin/"+brandingBuildVersion),
			"page_user_agent", ua, "source", "cef_settings.user_agent_product+native_page_route")
	}
}

//export goCefBrandOutcome
func goCefBrandOutcome(browserID, captureOnly C.int, cause *C.char) {
	if h := getActiveHost(); h != nil {
		if cause == nil {
			h.log.Debug("browser UA-CH override applied", "module", moduleBrowser,
				"browser_id", int(browserID), "source", "native_frame_v8_bridge")
		} else {
			h.log.Warn("browser UA-CH override failed", "module", moduleBrowser,
				"browser_id", int(browserID), "cause", C.GoString(cause),
				"source", "native_frame_v8_bridge")
		}
	}
	_ = captureOnly
}

var brandingRequestReceipts sync.Map

//export goCefBrandRequestOutcome
func goCefBrandRequestOutcome(browserID, navigation, clientHints C.int, cause *C.char) {
	h := getActiveHost()
	if h == nil {
		return
	}
	if cause != nil {
		h.log.Warn("browser UA-CH request headers failed", "module", moduleBrowser,
			"browser_id", int(browserID), "cause", C.GoString(cause),
			"source", "cef_resource_request_handler")
		return
	}
	if navigation == 0 {
		return
	}
	if _, loaded := brandingRequestReceipts.LoadOrStore(int(browserID), true); loaded {
		return
	}
	// Sec-CH-UA is branded only when Chromium sent it (secure origin, hint
	// allowed); otherwise the request keeps Chromium's choice to omit it.
	secCHUA := "branded"
	if clientHints == 0 {
		secCHUA = "not_sent_by_chromium"
	}
	h.log.Debug("browser UA-CH request headers applied", "module", moduleBrowser,
		"browser_id", int(browserID), "sec_ch_ua", secCHUA,
		"source", "cef_resource_request_handler")
}

//export goCefBrandRequestRetire
func goCefBrandRequestRetire(browserID C.int) {
	brandingRequestReceipts.Delete(int(browserID))
}

//export goCefBrandWorkerOutcome
func goCefBrandWorkerOutcome(browserID C.int, outcome, cause *C.char) {
	if h := getActiveHost(); h != nil {
		attrs := []any{"module", moduleBrowser, "browser_id", int(browserID),
			"outcome", C.GoString(outcome), "source", "cef_worker_response_filter"}
		if cause != nil {
			attrs = append(attrs, "cause", C.GoString(cause))
			h.log.Warn("browser worker UA branding", attrs...)
		} else {
			h.log.Debug("browser worker UA branding", attrs...)
		}
	}
}

type brandVersion struct {
	Brand   string `json:"brand"`
	Version string `json:"version"`
}
