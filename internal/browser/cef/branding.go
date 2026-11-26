//go:build windows || darwin || linux

package cef

import (
	"encoding/json"
	"strings"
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
				"user_agent", ua, "source", "pinned_cef_sdk+cef_settings.user_agent")
			return
		}
		h.log.Info("browser user agent configured", "module", moduleBrowser,
			"user_agent", strings.TrimSuffix(ua, " Gormlin/"+brandingBuildVersion),
			"page_user_agent", ua, "source", "stock_cef+cdp_page_override")
	}
}

//export goCefBrandOutcome
func goCefBrandOutcome(browserID, captureOnly C.int, cause *C.char) {
	if h := getActiveHost(); h != nil {
		switch {
		case captureOnly != 0 && cause == nil:
			h.log.Debug("browser UA-CH metadata captured", "module", moduleBrowser, "browser_id", int(browserID))
		case captureOnly != 0:
			h.log.Debug("browser UA-CH metadata capture deferred", "module", moduleBrowser,
				"browser_id", int(browserID), "cause", C.GoString(cause))
		case cause == nil:
			h.log.Debug("browser UA-CH override applied", "module", moduleBrowser, "browser_id", int(browserID))
		default:
			h.log.Warn("browser UA-CH override failed", "module", moduleBrowser,
				"browser_id", int(browserID), "cause", C.GoString(cause))
		}
	}
}

type brandVersion struct {
	Brand   string `json:"brand"`
	Version string `json:"version"`
}

//export goCefBrandReadProduct
func goCefBrandReadProduct(raw *C.char, size C.int) *C.char {
	var version struct {
		Product string `json:"product"`
	}
	if json.Unmarshal(C.GoBytes(unsafe.Pointer(raw), size), &version) != nil || version.Product == "" {
		return nil
	}
	return C.CString(version.Product)
}

//export goCefBrandReadFrame
func goCefBrandReadFrame(raw *C.char, size C.int) *C.char {
	var tree struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if json.Unmarshal(C.GoBytes(unsafe.Pointer(raw), size), &tree) != nil || tree.FrameTree.Frame.ID == "" {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"frameId": tree.FrameTree.Frame.ID, "worldName": "Gormlin UA-CH",
	})
	if err != nil {
		return nil
	}
	return C.CString(string(payload))
}

//export goCefBrandReadWorld
func goCefBrandReadWorld(raw *C.char, size C.int) *C.char {
	var world struct {
		ID int `json:"executionContextId"`
	}
	if json.Unmarshal(C.GoBytes(unsafe.Pointer(raw), size), &world) != nil || world.ID <= 0 {
		return nil
	}
	// Read primitives from an isolated world. A page can replace Navigator
	// getters in its own world and must never supply browser-global metadata.
	const expression = `(async () => {
		const data = navigator.userAgentData;
		if (!data) return null;
		return {...await data.getHighEntropyValues([
			"platformVersion", "architecture", "model", "fullVersionList",
			"uaFullVersion", "bitness", "wow64", "formFactors"
		]), ua: navigator.userAgent};
	})()`
	payload, err := json.Marshal(map[string]any{
		"contextId": world.ID, "expression": expression, "awaitPromise": true, "returnByValue": true,
	})
	if err != nil {
		return nil
	}
	return C.CString(string(payload))
}

func appendGormlinBrand(brands []brandVersion, expectedVersion string) ([]brandVersion, bool) {
	for index, brand := range brands {
		if brand.Brand == "Chromium" && brand.Version == expectedVersion {
			result := append([]brandVersion{}, brands[:index+1]...)
			result = append(result, brandVersion{Brand: "Gormlin Chromium", Version: brand.Version})
			return append(result, brands[index+1:]...), true
		}
	}
	return nil, false
}

//export goCefBrandMetadata
func goCefBrandMetadata(raw *C.char, size C.int, product *C.char, userAgent *C.char) *C.char {
	var response struct {
		Result struct {
			Value struct {
				UA              string         `json:"ua"`
				Brands          []brandVersion `json:"brands"`
				FullVersionList []brandVersion `json:"fullVersionList"`
				UAFullVersion   string         `json:"uaFullVersion"`
				Platform        string         `json:"platform"`
				PlatformVersion *string        `json:"platformVersion"`
				Architecture    *string        `json:"architecture"`
				Model           *string        `json:"model"`
				Mobile          *bool          `json:"mobile"`
				Bitness         *string        `json:"bitness"`
				Wow64           *bool          `json:"wow64"`
				FormFactors     []string       `json:"formFactors"`
			} `json:"value"`
		} `json:"result"`
	}
	if json.Unmarshal(C.GoBytes(unsafe.Pointer(raw), size), &response) != nil {
		return nil
	}
	data := response.Result.Value
	_, fullVersion, present := strings.Cut(C.GoString(product), "/")
	major, _, _ := strings.Cut(fullVersion, ".")
	ua := C.GoString(userAgent)
	if !present || strings.TrimSuffix(ua, " Gormlin/"+brandingBuildVersion) != data.UA ||
		data.UAFullVersion != fullVersion || data.Platform == "" || data.PlatformVersion == nil ||
		data.Architecture == nil || data.Model == nil || data.Mobile == nil {
		return nil
	}
	brands, ok := appendGormlinBrand(data.Brands, major)
	full, fullOK := appendGormlinBrand(data.FullVersionList, fullVersion)
	if !ok || !fullOK {
		return nil
	}
	metadata := map[string]any{
		"brands": brands, "fullVersionList": full, "fullVersion": data.UAFullVersion,
		"platform": data.Platform, "platformVersion": *data.PlatformVersion,
		"architecture": *data.Architecture, "model": *data.Model, "mobile": *data.Mobile,
	}
	if data.Bitness != nil {
		metadata["bitness"] = *data.Bitness
	}
	if data.Wow64 != nil {
		metadata["wow64"] = *data.Wow64
	}
	if data.FormFactors != nil {
		metadata["formFactors"] = data.FormFactors
	}
	payload, err := json.Marshal(map[string]any{"userAgent": ua, "userAgentMetadata": metadata})
	if err != nil {
		return nil
	}
	return C.CString(string(payload))
}
