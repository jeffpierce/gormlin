package toolperm

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// maxGrants bounds the in-memory grant table. At the bound a new grant is
// refused with its cause rather than evicting one the operator still relies on.
const maxGrants = 500

// findGrant returns a live grant covering the call, or nil.
func (a *Authority) findGrant(req Request) *Grant {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, grant := range a.grants {
		if _, bound := a.boundGrants[grant.ID]; bound {
			continue
		}
		if grant.ConversationID != req.ConversationID || subjectRank(grant.Subject, req.Subjects) == 0 ||
			!agentMatches(grant.Agent, req.Agent) || !scopeMatches(grant.Scope, req.Scopes) {
			continue
		}
		covered := grant
		return &covered
	}
	return nil
}

// addGrant records "Allow for this conversation". The grant lives in memory
// only and ends when Gormlin stops or the operator revokes it.
func (a *Authority) addGrant(req Request, subject, scope string, binding *conversationGrantBinding) (Grant, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	agent := agentOrStar(req.Agent)
	if binding != nil {
		scope = binding.scope
	}
	for _, grant := range a.grants {
		key, bound := a.boundGrants[grant.ID]
		if (binding == nil && bound) || (binding != nil && (!bound || key != binding.key)) {
			continue
		}
		if grant.ConversationID == req.ConversationID && grant.Agent == agent && grant.Subject == subject && grant.Scope == scope {
			return grant, nil
		}
	}
	if len(a.grants) >= maxGrants {
		a.log.Warn("conversation grant table is full", "module", "tools", "limit", maxGrants, "conversation_id", req.ConversationID, "cause", "grant limit reached", "effect", "new grant refused until some are revoked")
		return Grant{}, fmt.Errorf("%d conversation grants are already held; revoke some in Admin before adding another", maxGrants)
	}
	a.grantSeq++
	grant := Grant{ID: fmt.Sprintf("grant-%d", a.grantSeq), ConversationID: req.ConversationID, Agent: agent,
		Subject: subject, Scope: scope, GrantedAt: time.Now().UTC().Format(time.RFC3339)}
	a.grants[grant.ID] = grant
	if binding != nil {
		a.boundGrants[grant.ID] = binding.key
	}
	return grant, nil
}

// Grants lists the live conversation grants, oldest first.
func (a *Authority) Grants() []Grant {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Grant, 0, len(a.grants))
	for _, grant := range a.grants {
		out = append(out, grant)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].GrantedAt != out[j].GrantedAt {
			return out[i].GrantedAt < out[j].GrantedAt
		}
		return len(out[i].ID) < len(out[j].ID) || (len(out[i].ID) == len(out[j].ID) && out[i].ID < out[j].ID)
	})
	return out
}

// Revoke ends one grant. An unknown id is an error: the operator asked to
// revoke something that is not there, and Admin must say so.
func (a *Authority) Revoke(id string) error {
	a.mu.Lock()
	grant, ok := a.grants[id]
	delete(a.grants, id)
	delete(a.boundGrants, id)
	a.mu.Unlock()
	if !ok {
		return fmt.Errorf("grant %q is not held (it may already be revoked or Gormlin restarted)", id)
	}
	a.log.Info("conversation grant revoked", "module", "tools", "receipt", true, "grant_id", id,
		"conversation_id", grant.ConversationID, "subject", grant.Subject, "scope", grant.Scope, "agent", grant.Agent)
	return nil
}

// previewScope names the target for a card.
func previewScope(scopes []string) string {
	if len(scopes) == 0 {
		return "(no specific target)"
	}
	return strings.Join(scopes, ", ")
}
