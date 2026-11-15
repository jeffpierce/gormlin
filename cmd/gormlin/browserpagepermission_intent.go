package main

import cef "github.com/jeffpierce/gormlin/internal/browser/cef"

// Retained by the bounded operation owner after the callback is consumed.
// Completion concerns current intent/settings, never original resource delivery.
type sessionPageIntent struct {
	browser    *browserWiring
	generation cef.SecureGeneration
	id         uint64
	origin     string
	names      []string
	complete   func(bool)
}

func (i *sessionPageIntent) Current() bool {
	if i == nil {
		return true
	}
	p := i.browser.pageAccess.sessionPolicy.Load()
	if p == nil || p.retired[i.generation] {
		return false
	}
	for _, name := range i.names {
		if p.rules[i.generation][pageRuleKey{i.origin, name}].intentID != i.id {
			return false
		}
	}
	return true
}
func (i *sessionPageIntent) Complete(accepted bool) {
	if i != nil && i.complete != nil {
		i.complete(accepted)
	}
}
