package codex

// inboundMessageReleaseScope keeps a buffered event's byte lease through the
// synchronous consumer, then releases it on the next message or return.
func inboundMessageReleaseScope() func(*InboundMessage) {
	var current *InboundMessage
	return func(next *InboundMessage) {
		if current != nil {
			current.releasePayload()
		}
		current = next
	}
}
