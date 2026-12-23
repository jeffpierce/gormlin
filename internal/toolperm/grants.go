package toolperm

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// maxGrants bounds the in-memory grant table. At the bound a new grant is
// refused with its cause rather than evicting one the operator still relies on.
const maxGrants = 500

// findGrant returns the oldest live grant covering the call, or nil. An approval
// can be bound to it, so it has to be the same one each time.
func (a *Authority) findGrant(req Request) *Grant {
	a.mu.Lock()
	defer a.mu.Unlock()
	var covered *Grant
	for _, grant := range a.grants {
		if _, bound := a.boundGrants[grant.ID]; bound || covered != nil && !olderGrant(grant.ID, covered.ID) {
			continue
		}
		if grant.ConversationID != req.ConversationID || subjectRank(grant.Subject, req.Subjects) == 0 ||
			!agentMatches(grant.Agent, req.Agent) || !scopeMatches(grant.Scope, req) {
			continue
		}
		covered = &grant
	}
	return covered
}

// olderGrant compares ids, which end in a running number.
func olderGrant(a, b string) bool { return len(a) < len(b) || len(a) == len(b) && a < b }

// addGrant records "Allow for this conversation". The grant lives in memory
// only and ends when Gormlin stops or the operator revokes it.
func (a *Authority) addGrant(req Request, subject, scope string, binding *conversationGrantBinding) (Grant, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.addGrantLocked(req, subject, scope, binding)
}

// addGrants records one answer for every scope it was given about, or for none.
func (a *Authority) addGrants(req Request, v Verdict) ([]Grant, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	asks := v.asked()
	if v.conversationBinding != nil && v.conversationBinding.helper {
		asks = []Verdict{v} // one grant for exactly the shown targets together
	}
	var grants []Grant
	var added []string
	for _, ask := range asks {
		before := a.grantSeq
		grant, err := a.addGrantLocked(req, ask.GrantSubject, ask.GrantScope, ask.conversationBinding)
		if err != nil {
			for _, id := range added {
				delete(a.grants, id)
				delete(a.boundGrants, id)
			}
			return nil, err
		}
		if a.grantSeq != before {
			added = append(added, grant.ID)
		}
		if !slices.Contains(grants, grant) {
			grants = append(grants, grant)
		}
	}
	return grants, nil
}

func (a *Authority) addGrantLocked(req Request, subject, scope string, binding *conversationGrantBinding) (Grant, error) {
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
		return olderGrant(out[i].ID, out[j].ID)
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

// previewTargets names the targets of the call for a card, apart from each
// other when the operator is asked about only some of them.
func previewTargets(req Request, v Verdict) string {
	if req.LocalRead {
		return previewScope(req.Scopes) // the two decisions concern the same file
	}
	var allowed []string
	asked := v.eachAsked(func(ask Verdict) string { return ask.Scope }) // a move may take from a place and still have to ask about reading it
	for _, part := range v.parts {
		if part.Outcome == Allow && !slices.Contains(allowed, part.Scope) && !slices.Contains(asked, part.Scope) {
			allowed = append(allowed, part.Scope)
		}
	}
	if len(allowed) == 0 {
		return previewScope(req.Targets())
	}
	return v.Scope + "\nAlready allowed: " + previewScope(allowed)
}

// previewScope names the target for a card.
func previewScope(scopes []string) string {
	if len(scopes) == 0 {
		return "(no specific target)"
	}
	return strings.Join(scopes, ", ")
}
