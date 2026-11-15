package main

import (
	"fmt"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxSecurePageRules = 2000

type sessionPageChoice struct {
	decision         string
	accepted, failed bool
	claimed          bool
	requestID        uint64
	intentID         uint64
	previous         *sessionPageChoice
}

func pagePermissionScope(profile cef.PagePermissionProfile) seam.BrowserPagePermissionScope {
	if profile.Secure {
		return "secure_session"
	}
	return "ordinary_site"
}

func (b *browserWiring) pagePermissionProfileCurrent(profile cef.PagePermissionProfile) bool {
	if !profile.Valid() {
		return false
	}
	if !profile.Secure {
		return true
	}
	b.secure.mu.Lock()
	defer b.secure.mu.Unlock()
	return b.secure.generation == profile.Generation && b.secure.mode != "" && !b.secure.retiring
}

// Secure choices belong only to their live generation; an absent choice asks.
// The shared reader also supplies native reconciliation, without ordinary
// Allow/Block inheritance. This host verdict is not native document proof.
func (b *browserWiring) pagePermissionVerdict(profile cef.PagePermissionProfile, origin string, names []string) (string, string) {
	if !b.pagePermissionProfileCurrent(profile) {
		return "invalid", "requesting_profile_unavailable"
	}
	p := b.pagePermissionPolicy(cef.PagePermissionPolicyQuery{Profile: profile, Origin: origin, Names: names})
	if !p.Valid {
		return "invalid", "requesting_profile_unavailable"
	}
	var rules []seam.PagePermissionRule
	for i, r := range p.Rules {
		if r.Pending {
			return "pending", names[i]
		}
		rules = append(rules, seam.PagePermissionRule{Origin: origin, Permission: names[i], Decision: r.Decision})
	}
	return pageVerdict(rules, origin, names)
}

func (b *browserWiring) rememberSecurePageChoice(p pendingPagePrompt, decision string) (*sessionPageIntent, error) {
	if !b.pagePermissionProfileCurrent(p.profile) {
		return nil, fmt.Errorf("the requesting secure session is no longer accepting choices")
	}
	b.pageAccess.sessionMu.Lock()
	defer b.pageAccess.sessionMu.Unlock()
	// Retirement records its exact generation under this memory-only owner
	// lock. A writer that passed the earlier eligibility read cannot recreate it.
	if b.pageAccess.retiredPermissionGenerations[p.profile.Generation] {
		return nil, fmt.Errorf("the requesting secure session is no longer accepting choices")
	}
	if b.pageAccess.sessionRules == nil {
		b.pageAccess.sessionRules = make(map[cef.SecureGeneration]map[pageRuleKey]*sessionPageChoice)
	}
	rules := b.pageAccess.sessionRules[p.profile.Generation]
	if rules == nil {
		rules = make(map[pageRuleKey]*sessionPageChoice)
	}
	additional := 0
	for _, name := range p.prompt.Permissions {
		if _, exists := rules[pageRuleKey{p.prompt.Origin, name}]; !exists {
			additional++
		}
	}
	if len(rules)+additional > maxSecurePageRules {
		return nil, fmt.Errorf("this secure session has reached its site-choice limit")
	}
	reservations := make(map[pageRuleKey]*sessionPageChoice)
	id := b.pageAccess.sessionRevision + 1
	for _, name := range p.prompt.Permissions {
		key := pageRuleKey{p.prompt.Origin, name}
		choice := &sessionPageChoice{decision: decision, requestID: p.requestID, intentID: id, previous: rules[key]}
		reservations[key], rules[key] = choice, choice
	}
	b.pageAccess.sessionRules[p.profile.Generation] = rules
	b.pageAccess.sessionRevision++
	b.publishSessionPagePolicyLocked()
	settled := false // protected by sessionMu, including native UI completion
	// Reserve capacity now without exposing an unaccepted decision to another
	// request. Pointer-owned settlement also survives out-of-order replies for
	// the same origin/permission without overwriting a newer reservation.
	intent := &sessionPageIntent{browser: b, generation: p.profile.Generation, id: id, origin: p.prompt.Origin, names: append([]string(nil), p.prompt.Permissions...)}
	intent.complete = func(accepted bool) {
		b.pageAccess.sessionMu.Lock()
		if settled {
			b.pageAccess.sessionMu.Unlock()
			return
		}
		settled = true
		current := b.pageAccess.sessionRules[p.profile.Generation]
		if accepted {
			for key, choice := range reservations {
				if current[key] != choice {
					accepted = false
					break
				}
			}
		}
		for key, choice := range reservations {
			choice.accepted, choice.failed = accepted, !accepted
			choice.claimed = false
			if accepted {
				choice.previous = nil
			}
			if current[key] != choice {
				continue
			}
			head := choice
			for head != nil && head.failed {
				head = head.previous
			}
			if head == nil {
				delete(current, key)
			} else {
				current[key] = head
			}
		}
		b.pageAccess.sessionRevision++
		b.publishSessionPagePolicyLocked()
		wake := b.pageAccess.wakePolicy
		b.pageAccess.sessionMu.Unlock()
		if wake != nil {
			wake()
		}
	}
	return intent, nil
}

// E calls only after matching actual retirement. A reversible close/Stay does
// not erase choices for the still-live generation, and no successor is touched.
func (b *browserWiring) retirePagePermissionSession(generation cef.SecureGeneration) {
	b.pageAccess.sessionMu.Lock()
	delete(b.pageAccess.sessionRules, generation)
	if b.pageAccess.retiredPermissionGenerations == nil {
		b.pageAccess.retiredPermissionGenerations = make(map[cef.SecureGeneration]bool)
	}
	b.pageAccess.retiredPermissionGenerations[generation] = true
	b.pageAccess.sessionRevision++
	b.publishSessionPagePolicyLocked()
	b.pageAccess.sessionMu.Unlock()
	b.mu.Lock()
	kept := b.pageAccess.prompts[:0]
	for _, p := range b.pageAccess.prompts {
		if p.profile.Secure && p.profile.Generation == generation {
			continue
		}
		kept = append(kept, p)
	}
	b.pageAccess.prompts = kept
	b.mu.Unlock()
	b.retirePagePermissionOperations(generation)
}
