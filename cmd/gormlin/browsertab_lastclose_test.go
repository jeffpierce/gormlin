package main

import (
	"io"
	"log/slog"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// Closing the only tab keeps its native child for Home, but the closed page
// must still be in the reopen history, and the same tab identity stays. This
// drives the two calls the live final-tab close makes (closeTab in
// browsertabs.go: prepareFinalHomeLocked, then recordFinalHomeIssued once
// the Home navigation is accepted); that path only reaches them for a tab that
// is neither secure nor private.
func TestLastTabCloseIsRecordedForReopen(t *testing.T) {
	only := &browserTabState{ID: "only", Handle: cef.Handle(7), URL: "https://result.test/post", Title: "Result", Pinned: true,
		postReached: true, lastGetURL: "https://form.test/"}
	b := &browserWiring{
		log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		tabs:         map[cef.Handle]*browserTabState{only.Handle: only},
		tabOrder:     []cef.Handle{only.Handle},
		activeHandle: only.Handle, activeTabID: only.ID, attached: true,
	}
	b.mu.Lock()
	intent := b.prepareFinalHomeLocked(only, *only)
	only.navigationIntent = intent.navigation.operation
	b.mu.Unlock()
	b.recordFinalHomeIssued(intent, intent.navigation.operation)
	if len(b.closedTabs) != 1 || b.closedTabs[0].ID != "only" || !b.closedTabs[0].Pinned || b.closedTabs[0].reopenSlot != 1 {
		t.Fatalf("closed tab not recorded: %+v", b.closedTabs)
	}
	if url, basis, _ := b.closedTabs[0].replayTarget(""); url != "https://form.test/" || basis != replayLastGet {
		t.Fatalf("reopen target = %q (%s), want the last GET url", url, basis)
	}
	if only.ID != "only" || b.activeTabID != only.ID || only.Pinned || !only.postReached || only.lastGetURL != "https://form.test/" {
		t.Fatalf("retained tab identity/replay state changed: id=%q active=%q pinned=%v", only.ID, b.activeTabID, only.Pinned)
	}
}
