package seam

// PalaceLimitAdjustment tells a caller when a bounded read used a clamped limit.
type PalaceLimitAdjustment struct {
	Parameter string `json:"parameter"`
	Requested int    `json:"requested"`
	Applied   int    `json:"applied"`
}
