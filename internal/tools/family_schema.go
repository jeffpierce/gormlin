package tools

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// buildFamilySchema is the one flat object a family advertises: a required
// action enum plus the union of its members' properties. The handler, not the
// schema, owns the action-specific rules, so there is no oneOf/anyOf/allOf at
// the top level.
func buildFamilySchema(spec FamilySpec, actions []*mountedAction) (json.RawMessage, error) {
	props := map[string]json.RawMessage{}
	seen := map[string]bool{}
	var names []string
	var required []string
	for _, a := range actions {
		names = append(names, a.action)
		schema, _, err := parseMemberSchema(a.member.Def)
		if err != nil {
			return nil, err
		}
		for field := range a.fields {
			props[field] = mergeProperty(props[field], schema.Properties[field], seen[field])
			seen[field] = true
		}
		if spec.Atomic {
			for _, r := range schema.Required {
				if r != "action" && a.fields[r] && !contains(required, r) {
					required = append(required, r)
				}
			}
		}
	}
	sort.Strings(required)
	out := map[string]any{"type": "object", "additionalProperties": false}
	if spec.Atomic {
		if len(required) > 0 {
			out["required"] = required
		}
	} else {
		out["required"] = []string{"action"}
		sort.Strings(names)
		raw, _ := json.Marshal(map[string]any{"type": "string", "enum": names})
		props["action"] = raw
	}
	out["properties"] = props
	return json.Marshal(out)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func canonical(raw json.RawMessage) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// mergeProperty keeps a property both members share. Equal schemas stay as
// they are; unequal ones are loosened to the common type, because the member
// handler still enforces its own bounds.
func mergeProperty(have, next json.RawMessage, seen bool) json.RawMessage {
	if !seen || canonical(have) == canonical(next) {
		return next
	}
	var a, b map[string]any
	_ = json.Unmarshal(have, &a)
	_ = json.Unmarshal(next, &b)
	out := map[string]any{}
	if a["type"] != nil && canonicalAny(a["type"]) == canonicalAny(b["type"]) {
		out["type"] = a["type"]
	}
	if d, ok := a["description"].(string); ok {
		out["description"] = d
	}
	raw, _ := json.Marshal(out)
	return raw
}

func canonicalAny(v any) string { b, _ := json.Marshal(v); return string(bytes.TrimSpace(b)) }

// familyDescription is the intro followed by each member's own text. A member
// whose actions carry a prefix says so once, so its text still reads true.
func familyDescription(spec FamilySpec, actions []*mountedAction) string {
	var parts []string
	if spec.Intro != "" {
		parts = append(parts, spec.Intro)
	}
	done := map[string]bool{}
	named := map[string][]string{}
	for _, a := range actions {
		key := a.member.Def.Name + "|" + a.member.Prefix + "|" + a.member.Implicit
		named[key] = append(named[key], a.action)
	}
	for _, a := range actions {
		key := a.member.Def.Name + "|" + a.member.Prefix + "|" + a.member.Implicit
		if done[key] {
			continue
		}
		done[key] = true
		text := strings.TrimSpace(a.member.Def.Description)
		if a.member.Text != "" {
			text = strings.TrimSpace(a.member.Text)
		}
		switch {
		case a.member.Implicit != "" || len(named[key]) == 1 && (a.member.Prefix != "" || len(a.member.Rename) > 0):
			text = "action=" + a.action + ": " + text
		case a.member.Prefix != "":
			text = "Actions " + a.member.Prefix + "* (the text below names each action without the " + a.member.Prefix + " prefix; call it as action=\"" + a.member.Prefix + "<name>\"): " + text
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n\n")
}
