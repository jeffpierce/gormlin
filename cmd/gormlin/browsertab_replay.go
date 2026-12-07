package main

import (
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// Replay bases: where a URL recorded for later replay came from.
const (
	replayCurrent  = "current"
	replayLastGet  = "last_get"
	replayHomepage = "homepage"
)

// noteAddressReplayable tracks, per address change, whether a GET reproduces
// the page. Callers hold b.mu.
func (t *browserTabState) noteAddressReplayable(address string, post bool) {
	if address != "" && address != "about:blank" {
		t.initialReplayObserved = true
	}
	t.postReached = post
	if !post && address != "" {
		t.lastGetURL = address
	}
}

// replayTarget is the one rule for every URL recorded to be replayed as a GET
// (saved open tabs, saved and live closed tabs): the current address when a GET
// reproduces it, else the tab's last GET-reached address, else the homepage.
// skipped is "current_entry_post" when the current address was passed over.
func (t *browserTabState) replayTarget(homepage string) (url, basis, skipped string) {
	if pending := t.homeSettlement; pending != nil && !pending.resolved && !pending.snapshot.untouchedHome && localHomeAddress(t.URL) {
		// The only prior page remains restart intent until retained acceptance
		// is known. This does not rewrite the observed live document as loaded.
		return pending.snapshot.replayTarget(homepage)
	}
	if !t.postReached {
		if t.initialReplayAccepted && !t.initialReplayObserved && t.initialReplayURL != "" {
			return t.initialReplayURL, replayCurrent, ""
		}
		return t.URL, replayCurrent, ""
	}
	if t.lastGetURL != "" {
		return t.lastGetURL, replayLastGet, "current_entry_post"
	}
	if homepage == "" {
		homepage = "about:blank"
	}
	return homepage, replayHomepage, "current_entry_post"
}

func (b *browserWiring) configuredHomepage() string {
	if b.homepage == nil {
		return ""
	}
	url, _ := b.homepage()
	return url
}

// replayTab is the persisted form of one tab: its replay URL and basis.
func (b *browserWiring) replayTab(t *browserTabState, homepage string, snap seam.BrowserTab) seam.BrowserTab {
	url, basis, skipped := t.replayTarget(homepage)
	snap.URL, snap.RestoreBasis = url, basis
	if skipped != "" && !t.Secure {
		b.log.Debug("browser tab replay url chosen", "module", string(seam.ModuleBrowser), "tab_id", t.ID,
			"restore_basis", basis, "skipped_cause", skipped, "replay_url", shell.RedactNavigationURL(url))
	}
	return snap
}

// restoreBasisAttrs are the receipt fields that explain, at the restore
// decision point, which URL a saved tab reopens on and why. A basis older than
// the field reads as current.
func restoreBasisAttrs(tab seam.BrowserTab) []any {
	basis := tab.RestoreBasis
	if basis == "" {
		basis = replayCurrent
	}
	attrs := []any{"restore_basis", basis}
	if basis != replayCurrent {
		attrs = append(attrs, "skipped_cause", "current_entry_post")
	}
	return attrs
}

// captureSession is the session snapshot headed for the saved layout. Every tab
// URL in it, open or closed, passes through replayTarget: this is the point
// where URLs are recorded for later replay as a GET.
func (b *browserWiring) captureSession(homepage string) browserlibrary.Snapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Secure tabs, open or closed, and their answers never reach the layout:
	// only history and the sealed cookie jar outlive them.
	snapshot := browserlibrary.Snapshot{History: append([]seam.BrowserHistoryEntry(nil), b.history...)}
	for _, tab := range b.tabs {
		b.reconcileHomeSettlementLocked(tab)
	}
	secureIDs := map[string]struct{}{}
	open := b.tabSnapshotsLocked()
	for i, tab := range open {
		if tab.Secure || tab.Private {
			secureIDs[tab.ID] = struct{}{}
			continue
		}
		open[i] = b.replayTab(b.tabByIDLocked(tab.ID), homepage, tab)
	}
	snapshot.Tabs, snapshot.ActiveID = persistableTabs(open, b.activeTabID)
	for i := range b.closedTabs {
		tab := &b.closedTabs[i]
		if tab.Secure || tab.Private {
			secureIDs[tab.ID] = struct{}{}
			continue
		}
		snapshot.Closed = append(snapshot.Closed, b.replayTab(tab, homepage,
			seam.BrowserTab{ID: tab.ID, Title: tab.Title, Loading: tab.Loading, Pinned: tab.Pinned,
				ClosedAt: tab.closedAt, CloseCause: tab.closeCause}))
	}
	for _, answer := range b.answers {
		if _, secure := secureIDs[answer.TabID]; !secure {
			snapshot.Answers = append(snapshot.Answers, answer)
		}
	}
	for id := range b.closedAnswers {
		snapshot.ClosedAnswers = append(snapshot.ClosedAnswers, id)
	}
	return snapshot
}

func (b *browserWiring) tabByIDLocked(id string) *browserTabState {
	for _, t := range b.tabs {
		if t.ID == id {
			return t
		}
	}
	return nil
}
