package toolperm

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type conversationGrantBinding struct {
	key      [32]byte
	scope    string
	revision uint64
	helper   bool
}

// EvaluateCombinedOperatorGrant combines the current executor's rules with
// the original operator's frozen and live rules. A bound approval can answer
// an Ask on either side, but can never override a Deny on either side.
func (a *Authority) EvaluateCombinedOperatorGrant(ctx context.Context, snapshot *seam.OperatorGrantSnapshot, req Request, live Verdict) Verdict {
	if live.Outcome == Deny {
		return live
	}
	original := a.EvaluateOperatorGrant(ctx, snapshot, req)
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

// HasBoundConversationApproval identifies a transient grant settled from an
// inherited Ask rather than a generic live conversation or saved-rule grant.
func (v Verdict) HasBoundConversationApproval() bool { return v.conversationBinding != nil }

// ConversationApprovalID identifies the bound temporary grant used to admit
// this action, so the effect recheck requires the very same authorization.
func (v Verdict) ConversationApprovalID() string {
	if v.Source == "operator_conversation_grant" && v.Outcome == Allow {
		return v.RuleKey
	}
	return ""
}
