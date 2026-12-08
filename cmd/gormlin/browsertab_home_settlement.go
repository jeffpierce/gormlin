package main

import (
	"errors"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Caller holds b.mu. Late acceptance keeps intent order in the one existing
// ClosedTabs slice; it does not deduplicate by the retained UI tab ID.
// The entry is stamped with when it closed; its cause is the caller's. This is
// where the list grows, so the runaway guard is applied here, naming each
// entry it drops.
func (b *browserWiring) insertClosedSnapshotLocked(snapshot browserTabState) {
	if snapshot.closedAt.IsZero() {
		snapshot.closedAt = time.Now().UTC()
	}
	if snapshot.closeCause == "" {
		// Every insert site names its cause; an empty one is a missed site,
		// recorded as such rather than guessed.
		snapshot.closeCause = closeCauseUnattributed
	}
	at := 0
	for at < len(b.closedTabs) && b.closedTabs[at].reopenOrder > snapshot.reopenOrder {
		at++
	}
	b.closedTabs = append(b.closedTabs, browserTabState{})
	copy(b.closedTabs[at+1:], b.closedTabs[at:])
	b.closedTabs[at] = snapshot
	kept, dropped := browserlibrary.GuardClosedTabs(b.closedTabs)
	b.closedTabs = kept
	for i := range dropped {
		browserlibrary.LogClosedTabEvicted(b.log, browserlibrary.ClosedTabEvictedAtClose, closedTabRecord(&dropped[i]))
	}
}

// closeCauseUnattributed marks a closed-tab entry whose insert site gave no
// cause: a bug to fix at that site, kept visible in the saved entry.
const closeCauseUnattributed = "unattributed"

// closedTabRecord is a closed tab's identity for its eviction receipt.
func closedTabRecord(t *browserTabState) seam.BrowserTab {
	return seam.BrowserTab{ID: t.ID, URL: t.URL, Title: t.Title, ClosedAt: t.closedAt, CloseCause: t.closeCause}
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
