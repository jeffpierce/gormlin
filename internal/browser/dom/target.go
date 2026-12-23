package dom

// Rect is a measured viewport rectangle in CSS pixels.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Target is the measured selector result consumed by the browser family. A
// non-empty Hazard is a refusal signal for later host-level input; Reason is
// the operator-safe explanation from the page measurement.
type Target struct {
	Rect   Rect   `json:"rect"`
	Hazard string `json:"hazard,omitempty"`
	Reason string `json:"reason,omitempty"`
	// SingleLine: a click on the target's centre focuses an input element.
	SingleLine bool `json:"single_line,omitempty"`
}
