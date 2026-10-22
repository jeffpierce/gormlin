package seam

// RequestAdjustment records one accepted setting, or one piece of replayed
// history, that an adapter did not send to the provider as accepted, with the
// adapter's closed reason. An adapter returns these on DispatchOutcome so the
// receipt says what actually ran, not only what was accepted; a degradation is
// never visible in logs alone. It carries setting names, closed codes and
// numbers only: never prompt, transcript, provider message or credential text.
type RequestAdjustment struct {
	// Setting is what was adjusted: temperature, max_tokens, thinking, effort,
	// or reasoning_replay (preserved provider reasoning in replayed history).
	Setting string `json:"setting"`
	// Decision is omitted, lowered, not_applied or dropped.
	Decision string `json:"decision"`
	// Reason is the adapter's closed reason code for the decision.
	Reason string `json:"reason"`
	// Requested and Sent are the accepted and wire values when they are a
	// number or a closed token ("" when not applicable or not sent).
	Requested string `json:"requested,omitempty"`
	Sent      string `json:"sent,omitempty"`
	// Count is how many items the decision affected (reasoning blocks omitted
	// or dropped from replay); 0 when it is not a count.
	Count int `json:"count,omitempty"`
}

// CloneRequestAdjustments returns an independent copy (nil when empty).
func CloneRequestAdjustments(in []RequestAdjustment) []RequestAdjustment {
	if len(in) == 0 {
		return nil
	}
	return append([]RequestAdjustment(nil), in...)
}
