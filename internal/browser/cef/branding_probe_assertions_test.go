//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"net/http"
	"runtime"
	"strings"
	"testing"
)

func assertBrandingProbe(t *testing.T, mode string, js map[string]jsObservation,
	requests map[string]http.Header) {
	expectedPlatform := map[string]string{"windows": "Windows", "linux": "Linux"}[runtime.GOOS]
	for name, observation := range js {
		if !observation.nativeAPI(expectedPlatform) {
			t.Errorf("%s UAData differs from native Chromium: shape=%+v mobile=%t platform=%q serialization_error=%q",
				name, observation.Shape, observation.Mobile, observation.Platform, observation.SerializationError)
		}
	}
	suffix := " Gormlin/" + brandingBuildVersion
	if mode == "stock" {
		if strings.Contains(js["page"].UA, " Gormlin/") ||
			len(js["page"].Entropy.FullVersionList) == 0 ||
			requests["/headers"].Get("Sec-CH-UA-Full-Version-List") == "" {
			t.Errorf("stock page branded: %q", js["page"].UA)
		}
		return
	}
	if !strings.HasSuffix(js["page"].UA, suffix) || !strings.HasSuffix(requests["/"].Get("User-Agent"), suffix) {
		t.Errorf("missing trailing %q from page or first request", suffix)
	}
	if mode == "full" {
		if !strings.Contains(requests["/"].Get("Sec-CH-UA"), "Chromium") ||
			requests["/headers"].Get("Sec-CH-UA-Full-Version-List") != "" ||
			len(js["page"].Entropy.FullVersionList) != 0 ||
			js["page"].Entropy.Architecture != "" || js["page"].Entropy.PlatformVersion != "" {
			t.Error("full settings override did not retain low-entropy hints and strip high-entropy hints as observed")
		}
		return
	}
	const branded = "Gormlin Chromium"
	if !strings.Contains(requests["/"].Get("Sec-CH-UA"), branded) ||
		!strings.Contains(requests["/headers"].Get("Sec-CH-UA-Full-Version-List"), branded) ||
		!strings.Contains(string(js["page"].Brands), branded) ||
		!strings.Contains(string(js["page"].JSON), branded) ||
		!strings.Contains(string(js["page"].ToJSON), branded) ||
		len(js["page"].Entropy.FullVersionList) < 3 || js["page"].Entropy.Architecture == "" ||
		js["page"].Entropy.UAFullVersion == "" {
		t.Error("page override missing Gormlin brand or native high-entropy client hints")
	}
	if !strings.Contains(string(js["frame"].Brands), branded) ||
		!strings.HasSuffix(js["frame"].UA, suffix) {
		t.Error("iframe did not inherit the page override")
	}
	if !strings.Contains(string(js["cross-frame"].Brands), branded) ||
		!strings.HasSuffix(js["cross-frame"].UA, suffix) ||
		!strings.Contains(requests["/cross-frame"].Get("Sec-CH-UA"), branded) ||
		!strings.Contains(requests["/cross-headers"].Get("Sec-CH-UA"), branded) {
		t.Error("cross-origin iframe did not inherit the page override")
	}
	if !strings.Contains(string(js["dedicated"].Brands), branded) ||
		!strings.HasSuffix(js["dedicated"].UA, suffix) || js["dedicated"].Marker != "worker-end" ||
		!strings.HasSuffix(js["dedicated"].ImportedUA, suffix) ||
		!strings.Contains(string(js["dedicated"].ImportedBrands), branded) {
		t.Error("dedicated worker did not inherit the page override")
	}
	for _, name := range []string{"module", "chunked", "integrity"} {
		if !strings.Contains(string(js[name].Brands), branded) ||
			!strings.HasSuffix(js[name].UA, suffix) || js[name].Marker == "" {
			t.Errorf("%s worker did not inherit page branding through the end of its body", name)
		}
	}
	for _, name := range []string{"blob", "data"} {
		if strings.Contains(string(js[name].Brands), branded) || strings.HasSuffix(js[name].UA, suffix) {
			t.Errorf("%s worker changed from stock metadata", name)
		}
	}
	stockUA := strings.TrimSuffix(requests["/"].Get("User-Agent"), suffix)
	for _, name := range []string{"shared", "service"} {
		path := "/" + name + ".js"
		if strings.Contains(string(js[name].Brands), branded) ||
			strings.HasSuffix(js[name].UA, suffix) || !js[name].stockHeaders(requests[path], stockUA) ||
			!js[name].sameNativeBrands(js["page"]) ||
			!js[name].sameNativeEntropy(js["page"]) {
			t.Errorf("%s worker did not retain stock Chromium UA and client hints", name)
		}
	}
}
