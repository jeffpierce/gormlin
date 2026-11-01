package toolperm

import (
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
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
func scopeMatches(ruleScope string, scopes []string) bool {
	if ruleScope == "*" {
		return true
	}
	for _, scope := range scopes {
		if scopeCovers(ruleScope, scope) {
			return true
		}
	}
	return false
}

func scopeCovers(ruleScope, scope string) bool {
	if rulePath, ok := strings.CutPrefix(ruleScope, "path:"); ok {
		callPath, isPath := strings.CutPrefix(scope, "path:")
		if !isPath {
			return false
		}
		rel, err := filepath.Rel(filepath.Clean(rulePath), filepath.Clean(callPath))
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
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
		rank := subjectRank(rule.Subject, req.Subjects)
		if rank == 0 || !agentMatches(rule.Agent, req.Agent) || !scopeMatches(rule.Scope, req.Scopes) {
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

// Evaluate decides one call. It never blocks: an Ask verdict is settled by Ask.
func (a *Authority) Evaluate(req Request) Verdict {
	security, revision := a.security()
	verdict := Verdict{Revision: revision, GrantSubject: req.Subject(), GrantScope: "*", Grantable: true}
	rule := bestRule(security.Permissions, req)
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
	switch {
	case rule != nil:
		verdict.Outcome, verdict.Source = Ask, "rule"
		verdict.Reason = "the operator's rule [" + verdict.RuleKey + "] asks first"
	case req.Risk == RiskDestructive || req.Risk == RiskUnreviewed:
		verdict.Outcome, verdict.Source, verdict.Grantable = Ask, "risk", false
		verdict.Reason = "a " + string(req.Risk) + " remote tool asks before each call"
	default:
		verdict.Outcome, verdict.Source = Allow, "default"
	}
	return verdict
}
