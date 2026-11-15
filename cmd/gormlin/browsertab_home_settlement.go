package main

import (
	"errors"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// Caller holds b.mu. Late acceptance keeps intent order in the one existing
// ClosedTabs slice; it does not deduplicate by the retained UI tab ID.
func (b *browserWiring) insertClosedSnapshotLocked(snapshot browserTabState) {
	at := 0
	for at < len(b.closedTabs) && b.closedTabs[at].reopenOrder > snapshot.reopenOrder {
		at++
	}
	b.closedTabs = append(b.closedTabs, browserTabState{})
	copy(b.closedTabs[at+1:], b.closedTabs[at:])
	b.closedTabs[at] = snapshot
}

// A restart capture may outrun the ticket's waiter. Observe its retained fact
// without waiting or confusing a superseded authority with discarded data.
func (b *browserWiring) reconcileHomeSettlementLocked(tab *browserTabState) {
	intent := tab.homeSettlement
	if intent == nil || intent.resolved || intent.navigation.ticket == nil {
		return
	}
	o, _ := intent.navigation.ticket.Observe()
	if !o.Settled {
		return
	}
	if o.Error == nil {
		b.recordFinalHomeIssuedLocked(intent, intent.operation)
		return
	}
	var refused *cef.NavigationNotStartedError
	if !o.EffectStarted || errors.As(o.Error, &refused) {
		intent.resolved = true
		tab.homeSettlement = nil
		if tab.homeIntent == intent {
			tab.homeIntent = nil
		}
		if tab.homePrompt == intent {
			tab.homePrompt = nil
		}
	}
}

// Native reset/accepted answer ends only this exact prompt binding. Its
// unresolved navigation snapshot remains separately owned until settlement.
func (b *browserWiring) releaseFinalHomePrompt(handle cef.Handle, id uint64) {
	b.mu.Lock()
	if tab := b.tabs[handle]; tab != nil && tab.homePrompt != nil && tab.homePrompt.promptID == id {
		tab.homePrompt = nil
	}
	b.mu.Unlock()
}
