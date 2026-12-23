package toolperm

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// subjectRank is how specific pattern is for this call: higher is more
// specific, zero means the pattern does not match.
func subjectRank(pattern string, subjects []string) int {
	for i, subject := range subjects {
		if pattern == subject {
			return len(subjects) - i
		}
	}
	return 0
}

func agentMatches(ruleAgent, agent string) bool {
	return ruleAgent == "*" || (agent != "" && strings.EqualFold(ruleAgent, agent))
}

// scopeMatches reports whether a rule or grant scope covers any scope of the
// call. "*" covers everything, including a call with no target.
func scopeMatches(ruleScope string, req Request) bool {
	if ruleScope == "*" {
		return true
	}
	covers := coversOr(req.Covers)
	for _, scope := range req.Scopes {
		if scopeCovers(ruleScope, scope, covers) {
			return true
		}
	}
	return false
}

func coversOr(covers func(rulePath, callPath string) bool) func(rulePath, callPath string) bool {
	if covers == nil {
		return pathid.Covers
	}
	return covers
}

func scopeCovers(ruleScope, scope string, covers func(rulePath, callPath string) bool) bool {
	if rulePath, ok := strings.CutPrefix(ruleScope, "path:"); ok {
		callPath, isPath := strings.CutPrefix(scope, "path:")
		if !isPath {
			return false
		}
		// The call's path is already resolved (links and junctions followed);
		// the rule's folder is resolved the same way and compared by file
		// identity, so the rule decides the same paths the read boundary does.
		return covers(rulePath, callPath)
	}
	return strings.EqualFold(ruleScope, scope)
}

// bestRule returns the most specific rule matching the call (subject first,
// then scope, then agent), with deny > ask > always_allow breaking ties.
func bestRule(rules []seam.PermissionRule, req Request) *seam.PermissionRule {
	var best *seam.PermissionRule
	bestScore, bestLevel := 0, 0
	for i := range rules {
		rule := &rules[i]
		if req.LocalRead && rule.Scope == "*" {
			continue
		}
		rank := subjectRank(rule.Subject, req.Subjects)
		if rank == 0 || !agentMatches(rule.Agent, req.Agent) || !scopeMatches(rule.Scope, req) {
			continue
		}
		score := rank * 100
		if rule.Scope != "*" {
			score += 10
		}
		if rule.Agent != "*" {
			score++
		}
		level := levelOrder(rule.Level)
		if best == nil || score > bestScore || (score == bestScore && level > bestLevel) {
			best, bestScore, bestLevel = rule, score, level
		}
	}
	return best
}

// Evaluate decides one call, each of its scopes on its own. It never blocks: an
// Ask verdict is settled by Ask.
func (a *Authority) Evaluate(req Request) Verdict {
	security, revision := a.security()
	return eachScope(req, func(one Request) Verdict { return a.evaluateScope(security.Permissions, revision, one) })
}

func (a *Authority) evaluateScope(rules []seam.PermissionRule, revision uint64, req Request) Verdict {
	if req.held != nil {
		return evaluateHeld(rules, revision, req)
	}
	verdict := Verdict{Revision: revision, GrantSubject: req.Subject(), GrantScope: "*"}
	rule := bestRule(rules, req)
	if rule != nil {
		verdict.RuleKey = config.SecurityRuleKey(*rule)
		if rule.Scope != "*" && len(req.Scopes) > 0 {
			verdict.GrantScope = req.Scopes[0]
		}
		switch rule.Level {
		case seam.PermissionDeny:
			verdict.Outcome, verdict.Source = Deny, "rule"
			verdict.Reason = "the operator's rule [" + verdict.RuleKey + "] denies this"
			return verdict
		case seam.PermissionAlwaysAllow:
			verdict.Outcome, verdict.Source = Allow, "rule"
			return verdict
		}
	}
	if grant := a.findGrant(req); grant != nil {
		verdict.Outcome, verdict.Source, verdict.RuleKey = Allow, "grant", grant.ID
		return verdict
	}
	// Tools are allowed by default; only an operator rule makes a call ask.
	if rule != nil {
		verdict.Outcome, verdict.Source = Ask, "rule"
		verdict.Reason = "the operator's rule [" + verdict.RuleKey + "] asks first"
		return verdict
	}
	verdict.Outcome, verdict.Source = Allow, "default"
	return verdict
}
