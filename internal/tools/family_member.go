package tools

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Member is one operation set mounted into a provider-visible family
// (DESIGN 6.7). Def supplies the member's schema and text; Handler is the
// member's own function over the shared controller. The family, not the
// member, is the provider-visible definition and the permission family.
type Member struct {
	// Prefix is put in front of each of the member's native actions to make
	// the family action name (worker_ + query = worker_query).
	Prefix string
	// Implicit names the single family action of a member that has no action
	// enum of its own (dag_hold mounted as task_hold). It is removed from the
	// handler's arguments.
	Implicit string
	// Rename gives a native action a family name of its own, instead of
	// Prefix+native (provider_models list mounted as list_models).
	Rename map[string]string
	// Only limits the mount to these native actions; empty means every
	// action in the member's enum.
	Only []string
	// Fields limits the properties this mount exposes; nil means every
	// property of the member's schema except action.
	Fields []string
	// Wait lists the family actions that wait on the operator without a
	// deadline (the member handler is mounted RegisterOperatorWait-style).
	Wait []string
	// Text replaces Def.Description in the family text when it is not empty.
	Text string
	Def  ToolDefinition
	// Handler receives the call with Name set to Def.Name and, when the member
	// has an action enum, the native action restored in its arguments.
	Handler RichHandler
}

// FamilySpec describes the provider-visible definition a set of members forms.
type FamilySpec struct {
	Name  string
	Intro string
	// Atomic marks a definition with one implicit action: its schema carries
	// no action property and the permission subject is Name.Action.
	Atomic bool
	Action string
}

type mountedAction struct {
	family, action, native string
	member                 Member
	fields                 map[string]bool
	wait                   bool
}

type memberSchema struct {
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
}

func parseMemberSchema(def ToolDefinition) (memberSchema, []string, error) {
	var s memberSchema
	if err := json.Unmarshal(def.InputSchema, &s); err != nil {
		return s, nil, fmt.Errorf("tool %s schema: %w", def.Name, err)
	}
	var enum []string
	if raw, ok := s.Properties["action"]; ok {
		var node struct {
			Enum []string `json:"enum"`
		}
		_ = json.Unmarshal(raw, &node)
		enum = node.Enum
	}
	return s, enum, nil
}

// expand turns a member into its family actions.
func (m Member) expand(family string) ([]*mountedAction, memberSchema, error) {
	schema, enum, err := parseMemberSchema(m.Def)
	if err != nil {
		return nil, schema, err
	}
	fields := map[string]bool{}
	for name := range schema.Properties {
		if name != "action" {
			fields[name] = true
		}
	}
	if m.Fields != nil {
		fields = map[string]bool{}
		for _, name := range m.Fields {
			if _, ok := schema.Properties[name]; !ok {
				return nil, schema, fmt.Errorf("tool %s has no field %q to mount", m.Def.Name, name)
			}
			fields[name] = true
		}
	}
	wait := map[string]bool{}
	for _, name := range m.Wait {
		wait[name] = true
	}
	var out []*mountedAction
	if m.Implicit != "" {
		out = append(out, &mountedAction{family: family, action: m.Implicit, member: m, fields: fields, wait: wait[m.Implicit]})
		return out, schema, nil
	}
	if len(enum) == 0 {
		return nil, schema, fmt.Errorf("tool %s has no action enum and no Implicit action", m.Def.Name)
	}
	only := map[string]bool{}
	for _, name := range m.Only {
		only[name] = true
	}
	for _, native := range enum {
		if len(only) > 0 && !only[native] {
			continue
		}
		name := m.Prefix + native
		if renamed, ok := m.Rename[native]; ok {
			name = renamed
		}
		out = append(out, &mountedAction{family: family, action: name, native: native, member: m, fields: fields, wait: wait[name]})
	}
	return out, schema, nil
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func joinQuoted(names []string) string {
	return "\"" + strings.Join(names, "\", \"") + "\""
}
