package office

type Fidelity string

const (
	Faithful    Fidelity = "faithful"
	Approximate Fidelity = "approximate"
)

type Image struct {
	MediaType string `json:"media_type"`
	Bytes     []byte `json:"bytes"`
}

type Document struct {
	HTML     string   `json:"html"`
	Images   []Image  `json:"images"`
	Fidelity Fidelity `json:"fidelity"`
	Notes    []string `json:"notes"`
}

type Presentation struct {
	Width    float64  `json:"width"`
	Height   float64  `json:"height"`
	Slides   []string `json:"slides"`
	Fidelity Fidelity `json:"fidelity"`
	Notes    []string `json:"notes"`
}

type Result struct {
	Document     *Document     `json:"document,omitempty"`
	Presentation *Presentation `json:"presentation,omitempty"`
}
