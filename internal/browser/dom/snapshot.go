// Package dom contains the typed shapes of the browser host's native DOM reads.
package dom

// SnapshotElement is the interaction-map shape ported from the old browser
// package's dom.go:33-43. Coordinates are viewport CSS pixels.
type SnapshotElement struct {
	Tag      string `json:"tag"`
	Role     string `json:"role,omitempty"`
	Text     string `json:"text,omitempty"`
	Href     string `json:"href,omitempty"`
	Selector string `json:"selector"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Visible  bool   `json:"visible"`
}
