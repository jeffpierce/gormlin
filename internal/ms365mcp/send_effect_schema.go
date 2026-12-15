package ms365mcp

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"
	"strings"
)

// Read the same pinned tools/list descriptions that qualify the live wire
// schema. Even if the provider's validator permits additional properties,
// an exact preview never ignores a field it doesn't recognize.
type sendEffectSchema struct {
	Type       sendEffectTypes              `json:"type"`
	Properties map[string]*sendEffectSchema `json:"properties"`
	Required   []string                     `json:"required"`
	Enum       []json.RawMessage            `json:"enum"`
	Items      *sendEffectSchema            `json:"items"`
	AnyOf      []*sendEffectSchema          `json:"anyOf"`
}

type sendEffectTypes []string

func (t *sendEffectTypes) UnmarshalJSON(raw []byte) error {
	if len(raw) > 0 && raw[0] == '[' {
		var names []string
		if err := json.Unmarshal(raw, &names); err != nil {
			return err
		}
		*t = names
		return nil
	}
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		return err
	}
	*t = sendEffectTypes{name}
	return nil
}

var sendEffectSchemas = reviewedEffectSchemas()

func reviewedEffectSchemas() map[string]*sendEffectSchema {
	out := map[string]*sendEffectSchema{}
	for _, tool := range []string{"send-mail", "create-calendar-event"} {
		raw, err := reviewedSchemas.ReadFile("testdata/" + tool + ".json")
		var schema sendEffectSchema
		if err == nil && json.Unmarshal(raw, &schema) == nil && schema.Properties["body"] != nil {
			out[tool] = &schema
		}
	}
	return out
}

func (s *sendEffectSchema) keys() []string {
	if s == nil {
		return nil
	}
	return sortedKeys(s.Properties)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func effectField(path, key string) string {
	if len(key) > 72 || key == "" || strings.IndexFunc(key, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '@' || r == '-')
	}) >= 0 {
		key = "(unrecognized field name)"
	}
	if path == "" {
		return key
	}
	return path + "." + key
}

func (s *sendEffectSchema) check(raw json.RawMessage, path string) error {
	if path == "" && (len(raw) == 0 || raw[0] != '{') {
		return sendProblem("request", "expected an object")
	}
	if s == nil || len(raw) == 0 {
		return sendProblem(path, "the field is not in the reviewed schema")
	}
	if len(s.AnyOf) > 0 {
		var first error
		for _, part := range s.AnyOf {
			err := part.check(raw, path)
			if err == nil {
				return nil
			}
			if first == nil {
				first = err
			}
			// If this alternative can describe the value's shape, prefer its
			// specific field refusal over a different alternative's type error.
			if part.accepts(raw) {
				first = err
			}
		}
		return first
	}
	if !s.accepts(raw) {
		return sendProblem(path, "the value does not match the reviewed field type")
	}
	if len(s.Enum) > 0 && !slices.ContainsFunc(s.Enum, func(v json.RawMessage) bool { return bytes.Equal(v, raw) }) {
		return sendProblem(path, "the value is not in the reviewed list")
	}
	switch raw[0] {
	case '{':
		var fields sendObject
		if json.Unmarshal(raw, &fields) != nil {
			return sendProblem(path, "expected an object")
		}
		for _, key := range s.Required {
			if _, found := fields[key]; !found {
				return sendProblem(effectField(path, key), "this required field is missing")
			}
		}
		for _, key := range sortedKeys(fields) {
			if err := s.Properties[key].check(fields[key], effectField(path, key)); err != nil {
				return err
			}
		}
	case '[':
		var rows []json.RawMessage
		if json.Unmarshal(raw, &rows) != nil {
			return sendProblem(path, "expected a list")
		}
		for _, row := range rows {
			if err := s.Items.check(row, path+"[]"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *sendEffectSchema) accepts(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var kind string
	switch raw[0] {
	case '{':
		kind = "object"
	case '[':
		kind = "array"
	case '"':
		kind = "string"
	case 'n':
		kind = "null"
	case 't', 'f':
		kind = "boolean"
	default:
		if raw[0] != '-' && (raw[0] < '0' || raw[0] > '9') {
			return false
		}
		return slices.Contains(s.Type, "number") || slices.Contains(s.Type, "integer")
	}
	return slices.Contains(s.Type, kind)
}
