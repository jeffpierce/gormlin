package seam

// ComposerSettings controls the local unsend window. Zero sends immediately;
// an absent stored section uses DefaultComposerSendHoldMS.
type ComposerSettings struct {
	SendHoldMS int64 `json:"send_hold_ms"`
}

const DefaultComposerSendHoldMS int64 = 1500
