package mcpclient

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Use only this session's unambiguous catalog entry. Never interpret server
// error prose as a schema, or copy it into a trusted host note.
func (s *runtimeSession) numberHint(tool string, arguments json.RawMessage) string {
	s.mu.RLock()
	var descriptor json.RawMessage
	if !s.catalogStale && !s.retired {
		for _, item := range s.catalog {
			if item.Name == tool {
				if descriptor != nil {
					descriptor = nil
					break
				}
				descriptor = item.Descriptor
			}
		}
	}
	s.mu.RUnlock()
	if descriptor == nil {
		return ""
	}
	var desc, args map[string]any
	if json.Unmarshal(descriptor, &desc) != nil || json.Unmarshal(arguments, &args) != nil {
		return ""
	}
	return quotedNumberHint(desc["inputSchema"], args, "arguments", 0)
}

var hintKey = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]{0,47}$`)
var hintNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// Show one concrete type correction, not a validation verdict or a retry.
// Limit host text to simple argument keys and exact JSON number literals.
func quotedNumberHint(schema, value any, path string, depth int) string {
	node, ok := schema.(map[string]any)
	if !ok || depth > 6 {
		return ""
	}
	switch v := value.(type) {
	case map[string]any:
		props, ok := node["properties"].(map[string]any)
		if !ok && node["properties"] != nil {
			return ""
		}
		for _, key := range slices.Sorted(maps.Keys(v)) {
			if !hintKey.MatchString(key) {
				continue
			}
			child, named := props[key]
			if !named {
				if node["patternProperties"] != nil {
					continue
				}
				child = node["additionalProperties"]
			}
			if hint := quotedNumberHint(child, v[key], path+"."+key, depth+1); hint != "" {
				return hint
			}
		}
	case string:
		if len(v) > 48 || !hintNumber.MatchString(v) {
			return ""
		}
		types, multiple := node["type"].([]any)
		if !multiple {
			types = []any{node["type"]}
		}
		numeric := ""
		for _, typ := range types {
			switch typ {
			case "number":
				numeric = "number"
			case "integer":
				if numeric == "" {
					numeric = "integer"
				}
			case "null":
			default:
				return ""
			}
		}
		if numeric == "" || (numeric == "integer" && strings.ContainsAny(v, ".eE")) {
			return ""
		}
		return fmt.Sprintf("MCP input schema: for %s use the JSON number %s, not the text %q. Leave integer and number fields unquoted. Gormlin did not change or retry the call.", path, v, v)
	}
	return ""
}
