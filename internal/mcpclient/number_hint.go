package mcpclient

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// toolDescriptor is this session's one current catalog entry for a tool, nil
// when there is none or more than one.
func (s *runtimeSession) toolDescriptor(tool string) json.RawMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var descriptor json.RawMessage
	if s.catalogStale || s.retired {
		return nil
	}
	for _, item := range s.catalog {
		if item.Name == tool {
			if descriptor != nil {
				return nil
			}
			descriptor = item.Descriptor
		}
	}
	return descriptor
}

// numberHint names a field the tool's schema types as a number and the call
// sent as text. It repeats no argument value and no key the schema does not
// declare, and copies nothing from the server's error.
func numberHint(descriptor, arguments json.RawMessage) string {
	var desc, args map[string]any
	if json.Unmarshal(descriptor, &desc) != nil || json.Unmarshal(arguments, &args) != nil {
		return ""
	}
	return quotedNumberHint(desc["inputSchema"], args, "arguments", 0)
}

var hintKey = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]{0,47}$`)
var hintNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// hintDialect matches the published drafts, which agree on every keyword read here.
var hintDialect = regexp.MustCompile(`^https?://json-schema\.org/(draft-0[0-7]|draft/20(19-09|20-12))/schema#?$`)

// hintReadable is false where a reference or an unknown dialect can change
// what the node's own keywords mean.
func hintReadable(node map[string]any) bool {
	for _, key := range []string{"$ref", "$dynamicRef", "$recursiveRef"} {
		if _, found := node[key]; found {
			return false
		}
	}
	dialect, declared := node["$schema"]
	uri, _ := dialect.(string)
	return !declared || hintDialect.MatchString(uri)
}

// quotedNumberHint reports a type mismatch, not a valid replacement: the
// field's other rules may refuse the same number unquoted.
func quotedNumberHint(schema, value any, path string, depth int) string {
	node, ok := schema.(map[string]any)
	if !ok || depth > 6 || !hintReadable(node) {
		return ""
	}
	switch v := value.(type) {
	case map[string]any:
		// A pattern can add rules to any key, declared or not.
		if node["patternProperties"] != nil {
			return ""
		}
		props, ok := node["properties"].(map[string]any)
		if !ok && node["properties"] != nil {
			return ""
		}
		for _, key := range slices.Sorted(maps.Keys(v)) {
			child, named := props[key]
			field := path + "." + key
			if !named {
				child, field = node["additionalProperties"], path+".*"
			} else if !hintKey.MatchString(key) {
				continue
			}
			if hint := quotedNumberHint(child, v[key], field, depth+1); hint != "" {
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
		return fmt.Sprintf("The tool's input schema types %s as %s, and this call sent it as quoted text. JSON numbers are written without quotes. Gormlin did not change or retry the call.", path, numeric)
	}
	return ""
}
