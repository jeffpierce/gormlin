package anthropic

import "fmt"

const maxAssistantBytes = 8 << 20

// StreamBoundError names a local bounded decode failure, not a provider
// rejection or proof of no effect. Partial output and usage remain uncertain.
type StreamBoundError struct {
	Resource string
	Limit    int
}

func (e *StreamBoundError) Error() string {
	return fmt.Sprintf("anthropic stream %s exceeds %d-byte bound", e.Resource, e.Limit)
}

func (s *assistantParts) reserveBytes(n int) error {
	if n > maxAssistantBytes-s.bytes {
		return &StreamBoundError{Resource: "assistant_content", Limit: maxAssistantBytes}
	}
	s.bytes += n
	return nil
}
