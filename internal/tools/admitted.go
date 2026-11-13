package tools

import (
	"fmt"
	"sort"
	"strings"
)

// CodeToolRoleDenied refuses a call whose family/action is outside the role's
// admitted set. It names the role and the subject.
const CodeToolRoleDenied = "ERR-TOOL-ROLE-DENIED"

// AdmittedTools is the set of family/action pairs one agent's role grants,
// resolved once when a turn is accepted (project lead, 2026-11-01). A nil set admits
// everything: a role with no tool list has every tool, and so does Prime.
// The set is immutable after Resolve, so it needs no lock.
type AdmittedTools struct {
	// Role names who the set belongs to, for the refusal sentence.
	Role  string
	all   bool
	pairs map[ActionKey]struct{}
}

// AdmitEverything is the set for Prime and for a role with no tool list.
func AdmitEverything(role string) *AdmittedTools { return &AdmittedTools{Role: role, all: true} }

// ResolveAdmitted turns a role's tool subjects into an admitted set against the
// registry's current definitions. A subject is "*", a family ("fs", "palace",
// "palace_memory") or "family.action". A subject that names nothing registered
// is an error: a typo in a role must not silently narrow or widen it.
func ResolveAdmitted(role string, subjects []string, defs []ToolDefinition) (*AdmittedTools, error) {
	out := &AdmittedTools{Role: role, pairs: map[ActionKey]struct{}{}}
	byFamily := map[string][]ActionKey{}
	for _, def := range defs {
		for _, pair := range definitionActionPairs(def) {
			byFamily[def.Name] = appendPair(byFamily[def.Name], pair)
			byFamily[pair.Family] = appendPair(byFamily[pair.Family], pair)
		}
	}
	for _, subject := range subjects {
		subject = strings.TrimSpace(subject)
		if subject == "*" {
			return AdmitEverything(role), nil
		}
		if subject == "" {
			return nil, fmt.Errorf("role %s tool list has an empty entry", role)
		}
		family, action, hasAction := strings.Cut(subject, ".")
		pairs, known := byFamily[family]
		if !known {
			return nil, fmt.Errorf("role %s tool list names %q, which is not a registered tool", role, family)
		}
		matched := false
		for _, pair := range pairs {
			if !hasAction || pair.Action == action {
				out.pairs[pair] = struct{}{}
				matched = true
			}
		}
		if !matched {
			return nil, fmt.Errorf("role %s tool list names %q, but %s has no action %q", role, subject, family, action)
		}
	}
	return out, nil
}

// ResolveServedAdmitted is ResolveAdmitted for a surface that serves only part
// of the catalog (a tool face): a subject whose family the surface does not
// serve grants nothing there, and is skipped rather than refused. A subject
// naming a served family with a wrong action is still an error.
func ResolveServedAdmitted(role string, subjects []string, served []ToolDefinition) (*AdmittedTools, error) {
	known := map[string]bool{}
	for _, def := range served {
		known[def.Name] = true
		for _, pair := range definitionActionPairs(def) {
			known[pair.Family] = true
		}
	}
	kept := make([]string, 0, len(subjects))
	for _, subject := range subjects {
		family, _, _ := strings.Cut(strings.TrimSpace(subject), ".")
		if family == "*" || known[family] {
			kept = append(kept, subject)
		}
	}
	return ResolveAdmitted(role, kept, served)
}

func appendPair(pairs []ActionKey, pair ActionKey) []ActionKey {
	for _, have := range pairs {
		if have == pair {
			return pairs
		}
	}
	return append(pairs, pair)
}

// Allows reports whether the canonical family/action pair is admitted. A nil
// set admits everything.
func (a *AdmittedTools) Allows(family, action string) bool {
	if a == nil || a.all {
		return true
	}
	_, ok := a.pairs[ActionKey{Family: family, Action: action}]
	return ok
}

// Subjects lists the admitted "family.action" subjects in order, for logs.
func (a *AdmittedTools) Subjects() []string {
	if a == nil || a.all {
		return []string{"*"}
	}
	out := make([]string, 0, len(a.pairs))
	for pair := range a.pairs {
		out = append(out, pair.Family+"."+pair.Action)
	}
	sort.Strings(out)
	return out
}

// Denial is the refusal sentence for a pair outside the set.
func (a *AdmittedTools) Denial(family, action string) string {
	role := ""
	if a != nil {
		role = a.Role
	}
	return fmt.Sprintf("%s: role %s does not grant %s.%s. Ask Prime to add it to the role's tool list.", CodeToolRoleDenied, role, family, action)
}
