package main

import (
	"context"
	"fmt"
)

// The ready stage must witness an actual existing-target presentation. Its
// retained owner survives startup waiter cancellation and never recreates tabs.
func (b *browserWiring) ensureStartupPresentation(ctx context.Context) error {
	if b.sessionSaveFenced() {
		return fmt.Errorf("startup presentation retained during close")
	}
	b.mu.Lock()
	tab := b.activeTabLocked()
	if tab == nil || b.adapter == nil {
		b.mu.Unlock()
		return nil
	}
	if !tab.Key.Valid() {
		b.mu.Unlock()
		return fmt.Errorf("startup presentation has no exact native key")
	}
	key, id, host := tab.Key, tab.ID, b.adapter.host
	b.mu.Unlock()
	b.persistence.mu.Lock()
	s := b.persistence.startupPresentation
	if s == nil || s.activation.target != key {
		s = &browserTabRestoreState{host: host, activeID: id,
			activation: &browserRestoreActivation{target: key, targetID: id, claimed: true}}
		b.persistence.startupPresentation = s
	}
	b.persistence.mu.Unlock()
	b.mu.Lock()
	if current := b.tabs[key.Handle()]; current != nil && current.Key == key {
		current.selection = s
	}
	b.mu.Unlock()
	return b.restoreSavedActivation(ctx, s)
}
