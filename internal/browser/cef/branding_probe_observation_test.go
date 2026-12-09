//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
)

type jsObservation struct {
	UA                 string             `json:"ua"`
	Brands             json.RawMessage    `json:"brands"`
	JSON               json.RawMessage    `json:"json"`
	ToJSON             json.RawMessage    `json:"toJSON"`
	SerializationError string             `json:"serializationError"`
	JSONMatches        bool               `json:"jsonMatches"`
	Mobile             bool               `json:"mobile"`
	Platform           string             `json:"platform"`
	Marker             string             `json:"marker"`
	ImportedUA         string             `json:"importedUA"`
	ImportedBrands     json.RawMessage    `json:"importedBrands"`
	Shape              brandingProbeShape `json:"shape"`
	Entropy            uaEntropy          `json:"entropy"`
}

type uaEntropy struct {
	Architecture    string         `json:"architecture"`
	Bitness         string         `json:"bitness"`
	Brands          []brandVersion `json:"brands"`
	FormFactors     []string       `json:"formFactors"`
	FullVersionList []brandVersion `json:"fullVersionList"`
	Mobile          bool           `json:"mobile"`
	Model           string         `json:"model"`
	Platform        string         `json:"platform"`
	PlatformVersion string         `json:"platformVersion"`
	UAFullVersion   string         `json:"uaFullVersion"`
	Wow64           bool           `json:"wow64"`
}

func (o jsObservation) nativeAPI(expectedPlatform string) bool {
	return o.Shape.native() && o.SerializationError == "" && o.JSONMatches &&
		len(o.JSON) > 0 && len(o.ToJSON) > 0 && !o.Mobile && o.Platform == expectedPlatform
}

func (o jsObservation) sameNativeEntropy(other jsObservation) bool {
	stripBrand := func(brands []brandVersion) []brandVersion {
		result := make([]brandVersion, 0, len(brands))
		for _, brand := range brands {
			if brand.Brand != "Gormlin Chromium" {
				result = append(result, brand)
			}
		}
		return result
	}
	left, right := o.Entropy, other.Entropy
	left.Brands, right.Brands = stripBrand(left.Brands), stripBrand(right.Brands)
	left.FullVersionList, right.FullVersionList = stripBrand(left.FullVersionList), stripBrand(right.FullVersionList)
	return reflect.DeepEqual(left, right)
}

func (o jsObservation) sameNativeBrands(other jsObservation) bool {
	var left, right []brandVersion
	if json.Unmarshal(o.Brands, &left) != nil || json.Unmarshal(other.Brands, &right) != nil {
		return false
	}
	stripBrand := func(brands []brandVersion) []brandVersion {
		result := make([]brandVersion, 0, len(brands))
		for _, brand := range brands {
			if brand.Brand != "Gormlin Chromium" {
				result = append(result, brand)
			}
		}
		return result
	}
	return reflect.DeepEqual(stripBrand(left), stripBrand(right))
}

func (o jsObservation) stockHeaders(headers http.Header, expectedUA string) bool {
	version := ""
	for _, brand := range o.Entropy.FullVersionList {
		if brand.Brand == "Chromium" {
			version = brand.Version
		}
	}
	full := headers.Get("Sec-CH-UA-Full-Version-List")
	return headers.Get("User-Agent") == expectedUA && version != "" &&
		(full == "" || strings.Contains(full, `"Chromium";v="`+version+`"`)) &&
		!strings.Contains(full, "Gormlin Chromium") &&
		!strings.Contains(headers.Get("Sec-CH-UA"), "Gormlin Chromium") &&
		o.Entropy.Architecture != "" && len(o.Entropy.FullVersionList) > 0
}
