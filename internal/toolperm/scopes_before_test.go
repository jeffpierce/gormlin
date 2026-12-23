package toolperm

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The decision code as it was when a call had one decision for all its scopes,
// for TestOneScopeDecidesAsBefore.
func (a *Authority) evaluateBefore(req Request) Verdict {
	security, revision := a.security()
	verdict := Verdict{Revision: revision, GrantSubject: req.Subject(), GrantScope: "*"}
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
	// Tools are allowed by default; only an operator rule makes a call ask.
	if rule != nil {
		verdict.Outcome, verdict.Source = Ask, "rule"
		verdict.Reason = "the operator's rule [" + verdict.RuleKey + "] asks first"
		return verdict
	}
	verdict.Outcome, verdict.Source = Allow, "default"
	return verdict
}

func (a *Authority) operatorGrantBefore(_ context.Context, g *seam.OperatorGrantSnapshot, req Request) Verdict {
	security, revision := a.security()
	out := Verdict{Outcome: Allow, Source: "operator_grant", Revision: revision, GrantSubject: req.Subject(), GrantScope: "*"}
	req.Agent, req.ConversationID = string(g.StandingAgentID), string(g.ConversationID)
	if g.ExecutionWorkspaceRoot != "" && g.WorkspaceRoot != "" {
		// Match the operator's project policies against the corresponding
		// paths when a trusted DAG owner gave the worker a dedicated checkout.
		req.Scopes = slices.Clone(req.Scopes)
		for i, scope := range req.Scopes {
			if path, ok := strings.CutPrefix(scope, "path:"); ok {
				req.Scopes[i] = "path:" + OperatorPath(g, path)
			}
		}
	}
	old, live := bestRule(g.SecurityRules, req), bestRule(security.Permissions, req)
	if old != nil && old.Level == seam.PermissionDeny {
		out.Outcome, out.Reason = Deny, "The operator’s permissions did not allow this action when the task started."
		return out
	}
	if live != nil && live.Level == seam.PermissionDeny {
		return disabledOperatorGrant(out)
	}
	if old != nil && old.Level == seam.PermissionAlwaysAllow &&
		(live == nil || live.Level != seam.PermissionAlwaysAllow || config.SecurityRuleKey(*live) != config.SecurityRuleKey(*old)) {
		return disabledOperatorGrant(out)
	}
	// An accepted temporary grant covers only its original scope. Historical
	// IDs alone are insufficient after restart: another grant can reuse them.
	had, has := false, false
	if old == nil || old.Level != seam.PermissionAlwaysAllow {
		a.mu.Lock()
		for _, saved := range g.ConversationGrants {
			if subjectRank(saved.Subject, req.Subjects) == 0 || !scopeMatches(saved.Scope, req.Scopes) {
				continue
			}
			had = true
			if v, ok := a.grants[string(saved.ID)]; ok && g.ConversationGrantEpoch == a.grantEpoch &&
				v.ConversationID == req.ConversationID && v.Subject == saved.Subject && v.Scope == saved.Scope && agentMatches(v.Agent, req.Agent) {
				has = true
			}
		}
		a.mu.Unlock()
	}
	if had && !has {
		return disabledOperatorGrant(out)
	}
	if !has && ((old != nil && old.Level == seam.PermissionAsk) || (live != nil && live.Level == seam.PermissionAsk)) {
		out.Outcome, out.Reason = Ask, "The operator’s permissions require approval for this action."
		if old != nil {
			out.RuleKey = "original: " + config.SecurityRuleKey(*old)
		}
		if live != nil {
			out.RuleKey += "; live: " + config.SecurityRuleKey(*live)
		}
		out.issuerConversationScope = "*"
		if len(req.Scopes) > 0 {
			out.GrantScope = req.Scopes[0]
			if (old != nil && old.Level == seam.PermissionAsk && old.Scope != "*") ||
				(live != nil && live.Level == seam.PermissionAsk && live.Scope != "*") {
				out.issuerConversationScope = req.Scopes[0]
			}
		}
	}
	return out
}

func (a *Authority) combinedGrantBefore(ctx context.Context, snapshot *seam.OperatorGrantSnapshot, req Request, live Verdict) Verdict {
	if live.Outcome == Deny {
		return live
	}
	original := a.operatorGrantBefore(ctx, snapshot, req)
	if original.Outcome == Deny {
		return original
	}
	if live.Revision != original.Revision {
		return disabledOperatorGrant(original)
	}
	if live.Outcome != Ask && original.Outcome != Ask {
		return live
	}
	out := live
	if out.Outcome != Ask {
		out = original
	}
	if a.grantEpoch == "" || req.Agent == "" || req.ConversationID == "" {
		// Without live actor identities only this one action can be approved.
		out.noConversationApproval = true
		return out
	}
	helper := req.ConversationID != string(snapshot.ConversationID) || req.Agent != string(snapshot.StandingAgentID) ||
		len(snapshot.WorkerConstraints) != 0 || snapshot.ExecutionWorkspaceRoot != ""
	var exactTargets []string
	scope := out.GrantScope
	if helper {
		// A helper gets only the exact shown targets. In particular a move can
		// keep its source while changing its destination.
		exactTargets = req.Scopes
		scope = strings.Join(req.Scopes, ", ")
	} else if original.Outcome == Ask && (live.Outcome != Ask || live.GrantScope == "*") {
		// Match the ordinary Ask scope (wildcard or first resolved scope).
		// When the accepted and live rule differ, the frozen rule can narrow it.
		scope = original.issuerConversationScope
	}
	if scope == "" {
		scope = "*"
	}
	encoded, _ := json.Marshal([]any{snapshot.PrincipalID, snapshot.ConversationID, snapshot.StandingAgentID,
		a.grantEpoch, snapshot.WorkspaceRoot, snapshot.ExecutionWorkspaceRoot, req.ConversationID, req.Agent, req.Subject(),
		helper, exactTargets, original.RuleKey, live.Source, live.RuleKey})
	b := conversationGrantBinding{key: sha256.Sum256(encoded), scope: scope, revision: original.Revision, helper: helper}
	a.mu.Lock()
	defer a.mu.Unlock()
	var grantedID string
	for id, key := range a.boundGrants {
		if key == b.key && (helper || scopeMatches(a.grants[id].Scope, req.Scopes)) &&
			(grantedID == "" || id < grantedID) {
			grantedID = id
		}
	}
	if grantedID != "" {
		out.Outcome, out.Source, out.RuleKey = Allow, "operator_conversation_grant", grantedID
		return out
	}
	out.conversationBinding = &b
	return out
}
