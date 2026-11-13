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
	// Value is an input, textarea or select's current value (a select's is its
	// chosen option text); nil on anything else and on a withheld field.
	Value          *string `json:"value,omitempty"`
	ValueTruncated bool    `json:"value_truncated,omitempty"`
	// ValueWithheld names why a secret field's value was not read
	// (native_fields.go).
	ValueWithheld string `json:"value_withheld,omitempty"`
	// Checked is a checkbox or radio button's state.
	Checked *bool `json:"checked,omitempty"`
}
