package toolperm

import (
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// eachScope decides a call about every one of its scopes on its own and takes
// the strictest. A move has two: a rule or grant on one end says nothing about
// the other. decide only ever sees a call with one scope or none.
func eachScope(req Request, decide func(Request) Verdict) Verdict {
	count := len(req.Scopes)
	if req.LocalRead {
		// The tool and fs.read must independently allow each path.
		count *= 2
	}
	if count < 2 && len(req.Reads)+len(req.Held) == 0 {
		v := decide(req)
		v.Scope = strings.Join(req.Scopes, "")
		return v
	}
	count += len(req.Reads)
	parts := make([]Verdict, count+len(req.Held))
	for i := range parts {
		one := req.at(i)
		parts[i] = decide(one)
		parts[i].Scope = one.Scopes[0]
		if i >= count-len(req.Reads) && i < count && parts[i].Outcome == Deny {
			parts[i].Reason = "the rules for reading what this takes along must allow it as well: " + parts[i].Reason
		}
	}
	return strictest(parts)
}

// at is the call about its i-th part only. Local reads have two per path. What
// a move takes along comes after the scopes, and the held paths come last.
func (r Request) at(i int) Request {
	held, reads := r.Held, r.Reads
	r.Held, r.Reads = nil, nil
	if first := len(r.Scopes); i >= first && i < first+len(reads) {
		r.Subjects, r.Scopes = SubjectChain("fs", "read", "", ""), []string{reads[i-first]}
		return r
	} else if first += len(reads); !r.LocalRead && i >= first {
		r.held, r.Scopes = &held[i-first], []string{"path:" + held[i-first].Path}
		return r
	}
	if r.LocalRead {
		if i%2 != 0 {
			r.Subjects = SubjectChain("fs", "read", "", "")
		}
		i /= 2
	}
	r.Scopes = []string{r.Scopes[i]}
	return r
}

// strictest is the decision on a call from those on its scopes: deny, then
// ask, then allow. An Ask is about every scope that asks.
func strictest(parts []Verdict) Verdict {
	strictness := map[Outcome]int{Deny: 3, Ask: 2, Allow: 1}
	out := parts[0]
	for _, part := range parts[1:] {
		if strictness[part.Outcome] > strictness[out.Outcome] ||
			part.Outcome == Allow && out.Outcome == Allow && out.Source == "default" {
			out = part
		}
	}
	out.parts = parts
	if out.Outcome != Ask {
		return out
	}
	out.onceOnly = slices.ContainsFunc(out.asked(), func(ask Verdict) bool { return ask.onceOnly })
	rules := out.eachAsked(func(ask Verdict) string { return ask.RuleKey })
	if len(rules) > 1 {
		out.RuleKey = strings.Join(rules, "; ")
		out.Reason = "the operator's rules [" + strings.Join(rules, "], [") + "] ask first"
	}
	out.Scope = previewScope(out.eachAsked(func(ask Verdict) string { return ask.Scope }))
	return out
}

// asked are the Asks an Ask verdict is made of, one for each scope that asks.
func (v Verdict) asked() []Verdict {
	if len(v.parts) == 0 {
		return []Verdict{v}
	}
	return slices.DeleteFunc(slices.Clone(v.parts), func(part Verdict) bool { return part.Outcome != Ask })
}

// eachAsked is what the Asks say, without repeats.
func (v Verdict) eachAsked(say func(Verdict) string) []string {
	var out []string
	for _, ask := range v.asked() {
		if said := say(ask); !slices.Contains(out, said) {
			out = append(out, said)
		}
	}
	return out
}

// rulesAsking are the keys of the rules an Ask is about.
func (v Verdict) rulesAsking() []string {
	if len(v.askRules) == 0 {
		return []string{v.RuleKey}
	}
	return slices.Clone(v.askRules)
}

// Answers reports whether the operator's yes to v also answers other. It
// counts for the rules that asked and, when the call had several scopes, only
// at the ones that were shown for the rule, or inside them. Rules that allow
// are no part of it: Always allow puts one beside an accepted Ask.
func (v Verdict) Answers(other Verdict) bool {
	if v.Outcome != Ask || other.Outcome != Ask {
		return false
	}
	for _, ask := range other.asked() {
		if !slices.ContainsFunc(v.asked(), func(yes Verdict) bool {
			shown := yes.rulesAsking()
			return (len(v.parts) == 0 || shownIn(yes.Scope, ask.Scope)) &&
				!slices.ContainsFunc(ask.rulesAsking(), func(rule string) bool { return !slices.Contains(shown, rule) })
		}) {
			return false
		}
	}
	return true
}

// shownIn compares by spelling: both were resolved when they were decided, and
// a link put there since must not widen an answer.
func shownIn(shown, scope string) bool {
	root, isPath := strings.CutPrefix(shown, "path:")
	path, bothPaths := strings.CutPrefix(scope, "path:")
	return shown == scope || isPath && bothPaths && pathid.Within(path, root)
}
