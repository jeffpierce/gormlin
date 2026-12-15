//go:build ceftrustedinput && (windows || linux)

package cef

type brandingProbeShape struct {
	OwnUA             bool     `json:"ownUA"`
	OwnUAData         bool     `json:"ownUAData"`
	UAGetter          bool     `json:"uaGetter"`
	DataGetter        bool     `json:"dataGetter"`
	StableData        bool     `json:"stableData"`
	HighEntropyNative bool     `json:"highEntropyNative"`
	ToJSONNative      bool     `json:"toJSONNative"`
	DataOwnKeys       []string `json:"dataOwnKeys"`
}

func (s brandingProbeShape) native() bool {
	return !s.OwnUA && !s.OwnUAData && s.UAGetter && s.DataGetter &&
		!s.StableData && s.HighEntropyNative && s.ToJSONNative && len(s.DataOwnKeys) == 0
}
