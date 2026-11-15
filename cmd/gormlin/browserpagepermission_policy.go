package main

import (
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
)

// Native admission/settlement calls only this memory view of the real owners.
// A pending newer intent fences old grants without pretending it is applied.
// A claimed intent is visible only to the exact request currently executing.
func (b *browserWiring) pagePermissionPolicy(q cef.PagePermissionPolicyQuery) cef.PagePermissionPolicy {
	p := cef.PagePermissionPolicy{Rules: make([]cef.PagePermissionRuleState, len(q.Names))}
	canonical, usable := canonicalPageOrigin(q.Origin)
	if !usable {
		return p
	}
	q.Origin = canonical // existing exact rule-key normalization, not document proof
	if !q.Profile.ContextValid() || (!q.ContextOnly && !q.Profile.Valid()) || b.pageAccess.current == nil {
		return p
	}
	session := b.pageAccess.sessionPolicy.Load()
	if q.Profile.Secure && session != nil && session.retired[q.Profile.Generation] {
		return p
	}
	stored, revision := b.pageAccess.current()
	p.ConfigRevision, p.Valid = revision, revision != 0
	if session != nil {
		p.SessionRevision = session.revision
	}
	for i, name := range q.Names {
		r := cef.PagePermissionRuleState{}
		if q.Profile.Secure {
			// Absence is Ask, even before the first immutable session view.
			// Neither ordinary Allow nor Block is a secure-session default.
			if session != nil {
				choice, ok := session.rules[q.Profile.Generation][pageRuleKey{q.Origin, name}]
				if ok {
					r.Decision = choice.decision
					r.Pending = choice.pending && !(choice.claimed && choice.requestID == q.RequestID && q.RequestID != 0)
				}
			}
		} else {
			r.Decision = config.PagePermissionDecision(stored, q.Origin, name)
		}
		p.Rules[i] = r
	}
	return p
}

func (b *browserWiring) claimSecurePageChoice(p pendingPagePrompt) error {
	b.pageAccess.sessionMu.Lock()
	defer b.pageAccess.sessionMu.Unlock()
	if b.pageAccess.retiredPermissionGenerations[p.profile.Generation] {
		return cef.ErrPagePermissionRuleChanged
	}
	rules := b.pageAccess.sessionRules[p.profile.Generation]
	for _, name := range p.prompt.Permissions {
		c := rules[pageRuleKey{p.prompt.Origin, name}]
		if c == nil || c.requestID != p.requestID || c.failed || (p.intentID != 0 && c.intentID != p.intentID) {
			return cef.ErrPagePermissionRuleChanged
		}
	}
	for _, name := range p.prompt.Permissions {
		rules[pageRuleKey{p.prompt.Origin, name}].claimed = true
	}
	b.pageAccess.sessionRevision++
	b.publishSessionPagePolicyLocked()
	return nil
}

func (b *browserWiring) pagePermissionAdmission(p pendingPagePrompt, d cef.PagePermissionDecision,
	keep cef.ChromiumKeeps, claim bool) (cef.PagePermissionStamp, error) {
	if claim {
		if err := b.claimSecurePageChoice(p); err != nil {
			return cef.PagePermissionStamp{}, err
		}
	}
	state := b.pagePermissionPolicy(cef.PagePermissionPolicyQuery{Profile: p.profile, RequestID: p.requestID,
		Origin: p.prompt.Origin, Names: p.prompt.Permissions})
	if !state.Valid {
		if d != cef.PagePermissionAccept {
			return state.PagePermissionStamp, nil
		}
		return state.PagePermissionStamp, cef.ErrPagePermissionRuleChanged
	}
	for _, r := range state.Rules {
		if r.Pending && d != cef.PagePermissionDismiss {
			return state.PagePermissionStamp, cef.ErrPagePermissionRulePending
		}
		if d == cef.PagePermissionAccept && r.Decision != "" && r.Decision != config.PagePermissionAllow {
			return state.PagePermissionStamp, cef.ErrPagePermissionRuleChanged
		}
		if keep == cef.ChromiumKeepsAllow && r.Decision != config.PagePermissionAllow {
			return state.PagePermissionStamp, cef.ErrPagePermissionRuleChanged
		}
		if keep == cef.ChromiumKeepsBlock && r.Decision != config.PagePermissionBlock {
			return state.PagePermissionStamp, cef.ErrPagePermissionRuleChanged
		}
	}
	return state.PagePermissionStamp, nil
}
