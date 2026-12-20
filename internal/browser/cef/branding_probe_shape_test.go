//go:build ceftrustedinput && (windows || linux)

package cef

type brandingProbeShape struct {
	Iterations           int      `json:"iterations"`
	RejectsWrongReceiver bool     `json:"rejectsWrongReceiver"`
	AcceptsData          bool     `json:"acceptsData"`
	OwnUA                bool     `json:"ownUA"`
	OwnUAData            bool     `json:"ownUAData"`
	UAGetter             bool     `json:"uaGetter"`
	DataGetter           bool     `json:"dataGetter"`
	StableData           bool     `json:"stableData"`
	HighEntropyNative    bool     `json:"highEntropyNative"`
	ToJSONNative         bool     `json:"toJSONNative"`
	DataOwnKeys          []string `json:"dataOwnKeys"`
}

func (s brandingProbeShape) native() bool {
	return s.Iterations == 1 && s.RejectsWrongReceiver && s.AcceptsData && !s.OwnUA && !s.OwnUAData && s.UAGetter && s.DataGetter &&
		!s.StableData && s.HighEntropyNative && s.ToJSONNative && len(s.DataOwnKeys) == 0
}
