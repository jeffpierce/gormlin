package toolperm

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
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
	if a.grantEpoch == "" || req.Agent == "" || req.ConversationID == "" || live.onceOnly || original.onceOnly {
		// Without live actor identities only this one action can be approved, and
		// so it is where a rule needs the link the call takes away.
		out := askOf(live, original)
		out.noConversationApproval = true
		return out
	}
	helper := req.ConversationID != string(snapshot.ConversationID) || req.Agent != string(snapshot.StandingAgentID) ||
		len(snapshot.WorkerConstraints) != 0 || snapshot.ExecutionWorkspaceRoot != "" || len(live.parts) != len(original.parts)
	if helper || len(live.parts) == 0 {
		return a.boundAsk(snapshot, req, live, original, helper)
	}
	parts := slices.Clone(live.parts)
	for i, part := range parts {
		if part.Outcome == Ask || original.parts[i].Outcome == Ask {
			parts[i] = a.boundAsk(snapshot, req.at(i), part, original.parts[i], false)
		}
	}
	return strictest(parts)
}

// askOf is, for each scope of the call, the Ask of the executor's own rules or
// else of the operator's. The answer is to the rules of both.
func askOf(live, original Verdict) Verdict {
	if len(live.parts) == 0 || len(live.parts) != len(original.parts) {
		return withAskRules(live, original)
	}
	parts := slices.Clone(live.parts)
	for i := range parts {
		if parts[i].Outcome == Ask || original.parts[i].Outcome == Ask {
			parts[i] = withAskRules(parts[i], original.parts[i])
		}
	}
	return strictest(parts)
}

func withAskRules(live, original Verdict) Verdict {
	switch {
	case live.Outcome != Ask:
		return original
	case original.Outcome == Ask:
		live.askRules = append(live.rulesAsking(), original.rulesAsking()...)
	}
	return live
}

// boundAsk answers an Ask with the approval bound to exactly these actors and
// rules, or leaves it to be asked with that binding.
func (a *Authority) boundAsk(snapshot *seam.OperatorGrantSnapshot, req Request, live, original Verdict, helper bool) Verdict {
	out := askOf(live, original)
	var exactTargets []string
	scope := out.GrantScope
	if helper {
		// A helper gets only the exact shown targets. In particular a move can
		// keep its source while changing its destination.
		exactTargets = req.Scopes
		scope = strings.Join(req.Scopes, ", ")
	} else if original.Outcome == Ask && (live.Outcome != Ask || live.GrantScope == "*") {
		// Match the ordinary Ask scope (wildcard or the resolved scope).
		// When the accepted and live rule differ, the frozen rule can narrow it.
		scope = original.issuerConversationScope
	}
	if scope == "" {
		scope = "*"
	}
	identity := []any{snapshot.PrincipalID, snapshot.ConversationID, snapshot.StandingAgentID,
		a.grantEpoch, snapshot.WorkspaceRoot, snapshot.ExecutionWorkspaceRoot, req.ConversationID, req.Agent, req.Subject(),
		helper, exactTargets, original.RuleKey, live.Source, live.RuleKey}
	for i := range live.parts { // a helper's call with several targets
		identity = append(identity, live.parts[i].Source, live.parts[i].RuleKey)
	}
	for i := range original.parts {
		identity = append(identity, original.parts[i].RuleKey)
	}
	encoded, _ := json.Marshal(identity)
	b := conversationGrantBinding{key: sha256.Sum256(encoded), scope: scope, revision: original.Revision, helper: helper}
	if grantedID := a.boundGrant(&b, req); grantedID != "" {
		out.Outcome, out.Source, out.RuleKey = Allow, "operator_conversation_grant", grantedID
		out.Scope, out.parts = strings.Join(req.Scopes, ", "), nil
		return out
	}
	out.conversationBinding = &b
	return out
}

// boundGrant is the live approval with this binding, empty for none.
func (a *Authority) boundGrant(b *conversationGrantBinding, req Request) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var grantedID string
	for id, key := range a.boundGrants {
		if key == b.key && (b.helper || scopeMatches(a.grants[id].Scope, req)) &&
			(grantedID == "" || id < grantedID) {
			grantedID = id
		}
	}
	return grantedID
}

// approvalID is what ConversationApprovalID says once the grants of the answer
// to v are held.
func (a *Authority) approvalID(v Verdict, grants []Grant) string {
	if v.conversationBinding == nil || v.conversationBinding.helper || len(v.parts) == 0 {
		return grants[0].ID
	}
	parts := slices.Clone(v.parts)
	for i, part := range parts {
		if b := part.conversationBinding; part.Outcome == Ask && b != nil {
			parts[i] = Verdict{Outcome: Allow, Source: "operator_conversation_grant", RuleKey: a.boundGrant(b, Request{Scopes: []string{part.Scope}})}
		}
	}
	return strictest(parts).ConversationApprovalID()
}

// HasBoundConversationApproval identifies a transient grant settled from an
// inherited Ask rather than a generic live conversation or saved-rule grant.
func (v Verdict) HasBoundConversationApproval() bool { return v.conversationBinding != nil }

// ConversationApprovalID identifies the bound temporary grant used to admit
// this action, so the effect recheck requires the very same authorization.
// A call with several scopes can stand on one for each.
func (v Verdict) ConversationApprovalID() string {
	if v.Outcome == Allow && len(v.parts) > 0 {
		var ids []string
		for _, part := range v.parts {
			if id := part.ConversationApprovalID(); id != "" {
				ids = append(ids, id)
			}
		}
		return strings.Join(ids, ",")
	}
	if v.Source == "operator_conversation_grant" && v.Outcome == Allow {
		return v.RuleKey
	}
	return ""
}
