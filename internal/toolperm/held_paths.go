package toolperm

import (
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ClosingRule is a rule at Deny or Ask on a path, whatever action it names.
type ClosingRule struct{ Subject, Path string }

// HeldPath is what a closing rule protects by a path that goes through a link
// the call takes away. The call would end the rule, so the rule decides it as if
// it named the call's own action.
type HeldPath struct {
	Subject string // of the rule
	Rule    string // the path as the rule names it
	Path    string // where that leads
}

// ClosingRules are the rules at Deny or Ask on a path for the call's agent, or
// for the operator's. The call's own action has no part in it.
func (a *Authority) ClosingRules(g *seam.OperatorGrantSnapshot, req Request) []ClosingRule {
	var out []ClosingRule
	for _, rule := range a.agentRules(g, req) {
		path, ok := strings.CutPrefix(rule.Scope, "path:")
		closing := ClosingRule{Subject: rule.Subject, Path: path}
		if ok && strings.TrimSpace(path) != "" && rule.Level != seam.PermissionAlwaysAllow && !slices.Contains(out, closing) {
			out = append(out, closing)
		}
	}
	return out
}

// Targets are the call's scopes and what the rules protect by the links it takes.
func (r Request) Targets() []string {
	targets := slices.Clone(r.Scopes)
	for _, held := range r.Held {
		targets = append(targets, "path:"+held.Path)
	}
	return targets
}

// evaluateHeld decides the call about the one held path it was narrowed to, by
// the rules on the action of the closing rule. An Always allow or a grant for the
// call's own action does not answer it, and neither does a grant for the rule's:
// that ends, and the link would stay gone.
func evaluateHeld(rules []seam.PermissionRule, revision uint64, req Request) Verdict {
	held, covers := *req.held, coversOr(req.Covers)
	verdict := Verdict{Outcome: Allow, Source: "default", Revision: revision, GrantSubject: req.Subject(), GrantScope: req.Scopes[0]}
	req.Subjects = nil
	for subject := held.Subject; subject != "*"; {
		req.Subjects = append(req.Subjects, subject)
		dot := strings.LastIndexByte(subject, '.')
		if dot < 0 {
			break
		}
		subject = subject[:dot]
	}
	req.Subjects = append(req.Subjects, "*")
	req.Covers = func(rulePath, callPath string) bool {
		return rulePath == held.Rule || covers(rulePath, callPath)
	}
	rule := bestRule(rules, req)
	if rule == nil || rule.Level == seam.PermissionAlwaysAllow {
		return verdict
	}
	verdict.RuleKey, verdict.Source = config.SecurityRuleKey(*rule), "rule"
	if rule.Level == seam.PermissionDeny {
		verdict.Outcome = Deny
		verdict.Reason = "the operator's rule [" + verdict.RuleKey + "] needs this link, so it cannot be removed, moved or replaced"
		return verdict
	}
	verdict.Outcome, verdict.onceOnly = Ask, true
	verdict.Reason = "the operator's rule [" + verdict.RuleKey + "] needs this link and asks first"
	return verdict
}

// evaluateOperatorHeld is evaluateHeld by the operator's accepted and live rules.
func evaluateOperatorHeld(accepted, live []seam.PermissionRule, revision uint64, req Request) Verdict {
	then, now := evaluateHeld(accepted, revision, req), evaluateHeld(live, revision, req)
	switch {
	case then.Outcome == Deny || now.Outcome == Allow:
		return then
	case then.Outcome == Ask && now.Outcome == Ask && then.RuleKey != now.RuleKey:
		then.askRules = []string{then.RuleKey, now.RuleKey}
		return then
	}
	return now
}
