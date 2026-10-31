package webmcp

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxNamedInCause = 8

// checkInput is the host's light check of the agent's input against the tool's
// schema: a JSON object of at most 64 KiB, the top-level required properties
// present and the top-level type and enum of each property that has one.
// Nested schema rules are left for the page. It returns the input to send ({}
// when the agent gave none).
func checkInput(input json.RawMessage, schemaRaw json.RawMessage) (json.RawMessage, *seam.WebMCPError) {
	trimmed := bytes.TrimSpace(input)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	if len(trimmed) > maxInputBytes {
		return nil, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseTooLarge, "the input is larger than 64 KiB")
	}
	if trimmed[0] != '{' {
		return nil, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseNotObject, "")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return nil, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseNotObject, "")
	}
	var schema struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schemaRaw, &schema); err != nil {
		// A required list or properties map of the wrong shape is the page's
		// own schema bug; it constrains nothing the host can check.
		schema.Required, schema.Properties = nil, nil
	}
	var missing []string
	for _, name := range schema.Required {
		if _, ok := fields[name]; !ok {
			missing = append(missing, cleanName(name, seam.WebMCPMaxCauseUnits))
		}
	}
	if len(missing) > 0 {
		if len(missing) > maxNamedInCause {
			missing = missing[:maxNamedInCause]
		}
		return nil, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseMissingRequired+strings.Join(missing, ","), "")
	}
	for name, value := range fields {
		prop, ok := schema.Properties[name]
		if ok && !propertyAccepts(prop, value) {
			return nil, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseTypeMismatch+cleanName(name, seam.WebMCPMaxCauseUnits), "")
		}
	}
	return trimmed, nil
}

// propertyAccepts checks one value against its property's type and enum.
func propertyAccepts(propRaw, value json.RawMessage) bool {
	var prop struct {
		Type json.RawMessage   `json:"type"`
		Enum []json.RawMessage `json:"enum"`
	}
	if err := json.Unmarshal(propRaw, &prop); err != nil {
		return true
	}
	if len(prop.Type) > 0 && !typeAccepts(prop.Type, value) {
		return false
	}
	if len(prop.Enum) > 0 {
		want, err := canonicalJSON(value)
		if err != nil {
			return false
		}
		for _, option := range prop.Enum {
			if got, err := canonicalJSON(option); err == nil && bytes.Equal(got, want) {
				return true
			}
		}
		return false
	}
	return true
}

// typeAccepts handles "type": "x" and "type": ["x","y"].
func typeAccepts(typeRaw, value json.RawMessage) bool {
	var one string
	var many []string
	switch {
	case json.Unmarshal(typeRaw, &one) == nil:
		many = []string{one}
	case json.Unmarshal(typeRaw, &many) != nil:
		return true
	}
	kind := jsonKind(value)
	for _, name := range many {
		if name == kind || (name == "number" && kind == "integer") {
			return true
		}
	}
	return false
}

// jsonKind names a JSON value's schema type; numbers with no fractional part
// are integers.
func jsonKind(value json.RawMessage) string {
	v := bytes.TrimSpace(value)
	if len(v) == 0 {
		return ""
	}
	switch v[0] {
	case '"':
		return "string"
	case '{':
		return "object"
	case '[':
		return "array"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	f, err := strconv.ParseFloat(string(v), 64)
	if err != nil {
		return ""
	}
	if f == math.Trunc(f) {
		return "integer"
	}
	return "number"
}
