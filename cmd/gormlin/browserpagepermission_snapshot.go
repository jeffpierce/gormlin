package main

import cef "github.com/jeffpierce/gormlin/internal/browser/cef"

type sessionPageRuleView struct {
	decision         string
	pending, claimed bool
	requestID        uint64
	intentID         uint64
}
type sessionPagePolicy struct {
	revision uint64
	retired  map[cef.SecureGeneration]bool
	rules    map[cef.SecureGeneration]map[pageRuleKey]sessionPageRuleView
}

// Same session owner, immutable publication. The dedicated sessionMu guards
// only map edits/copies: no browser/general mutex, IO, native call or wait.
// Native readers load this pointer and the config owner's pointer, never
// queue behind browser activity or Palace/durable configuration work.
func (b *browserWiring) publishSessionPagePolicyLocked() {
	p := &sessionPagePolicy{revision: b.pageAccess.sessionRevision, retired: make(map[cef.SecureGeneration]bool),
		rules: make(map[cef.SecureGeneration]map[pageRuleKey]sessionPageRuleView)}
	for g := range b.pageAccess.retiredPermissionGenerations {
		p.retired[g] = true
	}
	for generation, rules := range b.pageAccess.sessionRules {
		view := make(map[pageRuleKey]sessionPageRuleView, len(rules))
		for key, choice := range rules {
			for choice != nil && choice.failed {
				choice = choice.previous
			}
			if choice != nil {
				view[key] = sessionPageRuleView{decision: choice.decision, pending: !choice.accepted, claimed: choice.claimed, requestID: choice.requestID, intentID: choice.intentID}
			}
		}
		p.rules[generation] = view
	}
	b.pageAccess.sessionPolicy.Store(p)
}
