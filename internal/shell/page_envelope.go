//go:build windows || darwin || linux

package shell

import (
	"encoding/json"
	"fmt"
)

// pageEnvelope is the common PageChannel wire between the shell document and
// its CEF host. Platform code only chooses the browser handle and send path.
type pageEnvelope struct {
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

func marshalPageEnvelope(kind string, payload any) (string, error) {
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("shell: PostToPage(%q): payload does not marshal to JSON: %w", kind, err)
	}
	envelopeJSON, err := json.Marshal(pageEnvelope{Kind: kind, Payload: payloadJSON})
	if err != nil {
		return "", fmt.Errorf("shell: PostToPage(%q): envelope marshal failed: %w", kind, err)
	}
	return string(envelopeJSON), nil
}

func parsePageEnvelope(raw string) (pageEnvelope, error) {
	var envelope pageEnvelope
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return pageEnvelope{}, err
	}
	if envelope.Kind == "" {
		return pageEnvelope{}, fmt.Errorf("shell: page message kind is empty")
	}
	return envelope, nil
}
