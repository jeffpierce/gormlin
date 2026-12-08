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
	// Use both actor identities, and all targets in their original order.
	// In particular two calls to the same move operation can have a matching
	// source but different destinations.
	encoded, _ := json.Marshal([]any{snapshot.PrincipalID, snapshot.ConversationID, snapshot.StandingAgentID,
		a.grantEpoch, snapshot.WorkspaceRoot, snapshot.ExecutionWorkspaceRoot, req.ConversationID, req.Agent, req.Subject(), req.Scopes,
		original.RuleKey, live.Source, live.RuleKey})
	b := conversationGrantBinding{key: sha256.Sum256(encoded), scope: strings.Join(req.Scopes, ", "), revision: original.Revision}
	if b.scope == "" {
		b.scope = "*"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, key := range a.boundGrants {
		if key == b.key {
			out.Outcome, out.Source, out.RuleKey = Allow, "operator_conversation_grant", id
			return out
		}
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
