// Package ollamatags owns the wire shape and validity of one Ollama /api/tags
// inventory. Callers decide whether a decoded model is usable on their route.
package ollamatags

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var (
	ErrMissing = errors.New("ollama tags: models missing")
	ErrLimit   = errors.New("ollama tags: model count exceeds limit")
	ErrInvalid = errors.New("ollama tags: invalid inventory")
)

type Model struct {
	Name         string   `json:"name"`
	Model        string   `json:"model"`
	Digest       string   `json:"digest"`
	Size         int64    `json:"size"`
	RemoteModel  string   `json:"remote_model"`
	RemoteHost   string   `json:"remote_host"`
	Capabilities []string `json:"capabilities"`
	Details      Details  `json:"details"`
}

type Details struct {
	ContextLength *int64 `json:"context_length"`
}

type ShowFacts struct {
	Capabilities []string
	// ContextLength is the model's trained context (model_info), not the
	// context the daemon runs it with; see Parameters.RuntimeContext.
	ContextLength *int64
	Thinking      *ThinkingFacts
	Parameters    Parameters
}

type ThinkingFacts struct {
	Values  []seam.ModelThinkingValue
	Default *seam.ModelThinkingValue
}

// DecodeShow reads the model capabilities and context limit from /api/show.
// Ollama nests the context length under a model-specific model_info key, so the
// key name stays open and only the advertised suffix is interpreted.
func DecodeShow(raw []byte) (ShowFacts, error) {
	var body struct {
		Capabilities *[]string                  `json:"capabilities"`
		Details      Details                    `json:"details"`
		ModelInfo    map[string]json.RawMessage `json:"model_info"`
		Thinking     json.RawMessage            `json:"thinking"`
		Parameters   string                     `json:"parameters"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&body) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return ShowFacts{}, ErrInvalid
	}
	var result ShowFacts
	if body.Capabilities != nil {
		result.Capabilities = append([]string{}, (*body.Capabilities)...)
		if !validCapabilities(result.Capabilities) {
			return ShowFacts{}, ErrInvalid
		}
	}
	result.Thinking = decodeThinking(body.Thinking)
	result.Parameters = ShowParameters(body.Parameters)
	result.ContextLength = body.Details.ContextLength
	for key, rawValue := range body.ModelInfo {
		if key != "context_length" && !strings.HasSuffix(key, ".context_length") {
			continue
		}
		var value int64
		if json.Unmarshal(rawValue, &value) != nil || value < 0 ||
			(result.ContextLength != nil && *result.ContextLength != value) {
			return ShowFacts{}, ErrInvalid
		}
		result.ContextLength = &value
	}
	if result.ContextLength != nil && *result.ContextLength < 0 {
		return ShowFacts{}, ErrInvalid
	}
	return result, nil
}

func decodeThinking(raw json.RawMessage) *ThinkingFacts {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var body struct {
		Values  []json.RawMessage `json:"values"`
		Default json.RawMessage   `json:"default"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Values == nil && len(body.Default) == 0 {
		return nil
	}
	facts := &ThinkingFacts{}
	for _, rawValue := range body.Values {
		value, ok := decodeThinkingValue(rawValue)
		if !ok {
			return nil
		}
		facts.Values = append(facts.Values, value)
	}
	if len(body.Default) > 0 && string(body.Default) != "null" {
		value, ok := decodeThinkingValue(body.Default)
		if !ok {
			return nil
		}
		facts.Default = &value
	}
	return facts
}

func decodeThinkingValue(raw json.RawMessage) (seam.ModelThinkingValue, bool) {
	var boolean bool
	if json.Unmarshal(raw, &boolean) == nil {
		value := "false"
		if boolean {
			value = "true"
		}
		return seam.ModelThinkingValue{Type: "boolean", Value: value}, true
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && field(text, 128) {
		return seam.ModelThinkingValue{Type: "string", Value: text}, true
	}
	return seam.ModelThinkingValue{}, false
}

func (m Model) ID() string {
	if m.Model != "" {
		return m.Model
	}
	return m.Name
}

// Decode requires one complete JSON document and an explicit models array.
// It rejects duplicate IDs and invalid fields as a whole rather than exposing
// a short or partly decoded inventory as authoritative.
func Decode(raw []byte) ([]Model, error) {
	var body struct {
		Models *[]Model `json:"models"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if decoder.Decode(&body) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return nil, ErrInvalid
	}
	if body.Models == nil {
		return nil, ErrMissing
	}
	if len(*body.Models) > seam.ProviderModelLimit {
		return nil, ErrLimit
	}
	seen := make(map[string]bool, len(*body.Models))
	for _, model := range *body.Models {
		id := model.ID()
		if !field(id, 1024) || seen[id] || !optional(model.Name, 1024) ||
			!optional(model.Digest, 1024) || !optional(model.RemoteModel, 1024) ||
			len(model.RemoteHost) > 2048 || len(model.Capabilities) > 64 ||
			model.Size < 0 ||
			(model.Details.ContextLength != nil && *model.Details.ContextLength < 0) {
			return nil, ErrInvalid
		}
		if !validCapabilities(model.Capabilities) {
			return nil, ErrInvalid
		}
		seen[id] = true
	}
	return *body.Models, nil
}

func validCapabilities(values []string) bool {
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if !field(value, 128) || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

func field(value string, limit int) bool {
	return value != "" && len(value) <= limit && strings.TrimSpace(value) == value &&
		strings.IndexFunc(value, unicode.IsControl) < 0 && strings.IndexFunc(value, unicode.IsSpace) < 0
}

func optional(value string, limit int) bool { return value == "" || field(value, limit) }
