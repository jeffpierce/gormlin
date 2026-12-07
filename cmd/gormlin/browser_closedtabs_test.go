package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
)

// Secure and private tabs never reach the saved closed list: closing one
// leaves no recently closed entry, and an entry that does sit in memory (the
// final-Home path filters only secure) is still left out of the layout
// snapshot, as are open secure and private tabs.
func TestSecureAndPrivateClosedTabsNeverReachTheLayout(t *testing.T) {
	plain := &browserTabState{ID: "plain", Handle: cef.Handle(1), URL: "https://plain.test/"}
	secure := &browserTabState{ID: "secure", Handle: cef.Handle(2), URL: "https://secure.test/", Secure: true}
	private := &browserTabState{ID: "private", Handle: cef.Handle(3), URL: "https://private.test/", Private: true}
	keep := &browserTabState{ID: "keep", Handle: cef.Handle(4), URL: "https://keep.test/"}
	openSecure := &browserTabState{ID: "open-secure", Handle: cef.Handle(5), URL: "https://open-secure.test/", Secure: true}
	openPrivate := &browserTabState{ID: "open-private", Handle: cef.Handle(6), URL: "https://open-private.test/", Private: true}
	b := &browserWiring{
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		tabs: map[cef.Handle]*browserTabState{plain.Handle: plain, secure.Handle: secure, private.Handle: private,
			keep.Handle: keep, openSecure.Handle: openSecure, openPrivate.Handle: openPrivate},
		tabOrder:     []cef.Handle{plain.Handle, secure.Handle, private.Handle, keep.Handle, openSecure.Handle, openPrivate.Handle},
		activeHandle: keep.Handle, activeTabID: keep.ID, attached: true,
	}
	// Closing the secure tab starts its session retirement in the background;
	// without an adapter it has nothing to retire.
	defer func() {
		if err := b.waitBrowserSettlements(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	for _, h := range []cef.Handle{plain.Handle, secure.Handle, private.Handle} {
		b.presentationMu.Lock()
		changed, err := b.reconcileClosedTabLocked(h, "before_close_event")
		b.presentationMu.Unlock()
		if !changed || err != nil {
			t.Fatalf("close %d: changed=%v err=%v", h, changed, err)
		}
	}
	if len(b.closedTabs) != 1 || b.closedTabs[0].ID != plain.ID {
		t.Fatalf("closed list holds %+v, want only %q", b.closedTabs, plain.ID)
	}
	// A private entry in memory (recordLastTabClosed's guard checks Secure
	// only) must still be filtered at capture, as must a secure one.
	b.closedTabs = append(b.closedTabs, browserTabState{ID: "mem-private", URL: "https://mem-private.test/", Private: true},
		browserTabState{ID: "mem-secure", URL: "https://mem-secure.test/", Secure: true})
	snap := b.captureSession("gormlin://home")
	if len(snap.Closed) != 1 || snap.Closed[0].ID != plain.ID {
		t.Fatalf("saved closed tabs %+v, want only %q", snap.Closed, plain.ID)
	}
	for _, tab := range snap.Tabs {
		if tab.ID == openSecure.ID || tab.ID == openPrivate.ID {
			t.Fatalf("open %s tab reached the layout snapshot", tab.ID)
		}
	}
}

// Every closed-tab entry carries when it closed and who closed it, in memory
// and in the layout snapshot.
func TestClosedTabCarriesTimeAndCause(t *testing.T) {
	asked := &browserTabState{ID: "asked", Handle: cef.Handle(1), URL: "https://asked.test/"}
	unasked := &browserTabState{ID: "unasked", Handle: cef.Handle(2), URL: "https://unasked.test/"}
	declined := &browserTabState{ID: "declined", Handle: cef.Handle(3), URL: "https://declined.test/"}
	keep := &browserTabState{ID: "keep", Handle: cef.Handle(4), URL: "https://keep.test/"}
	b := &browserWiring{
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		tabs: map[cef.Handle]*browserTabState{asked.Handle: asked, unasked.Handle: unasked,
			declined.Handle: declined, keep.Handle: keep},
		tabOrder:     []cef.Handle{asked.Handle, unasked.Handle, declined.Handle, keep.Handle},
		activeHandle: keep.Handle, activeTabID: keep.ID, attached: true,
		tabCloses: map[cef.Handle]*tabCloseRequest{
			asked.Handle:    {tabID: asked.ID, source: causeAgentRequest, purpose: tabClosePage},
			declined.Handle: {tabID: declined.ID, source: "operator_close", purpose: tabClosePage, terminal: true},
		},
	}
	before := time.Now().UTC()
	for _, h := range []cef.Handle{asked.Handle, unasked.Handle, declined.Handle} {
		b.presentationMu.Lock()
		changed, err := b.reconcileClosedTabLocked(h, "before_close_event")
		b.presentationMu.Unlock()
		if !changed || err != nil {
			t.Fatalf("close %d: changed=%v err=%v", h, changed, err)
		}
	}
	after := time.Now().UTC()
	want := map[string]string{asked.ID: causeAgentRequest, unasked.ID: closeCauseUnrequestedNative,
		declined.ID: closeCauseUnrequestedNative}
	if len(b.closedTabs) != len(want) {
		t.Fatalf("closed list %+v", b.closedTabs)
	}
	for _, c := range b.closedTabs {
		if c.closeCause != want[c.ID] {
			t.Fatalf("%s close cause %q, want %q", c.ID, c.closeCause, want[c.ID])
		}
		if c.closedAt.Before(before) || c.closedAt.After(after) {
			t.Fatalf("%s closed at %v, outside %v..%v", c.ID, c.closedAt, before, after)
		}
	}
	snap := b.captureSession("gormlin://home")
	if len(snap.Closed) != len(want) {
		t.Fatalf("saved closed tabs %+v", snap.Closed)
	}
	for _, c := range snap.Closed {
		if c.CloseCause != want[c.ID] || c.ClosedAt.IsZero() {
			t.Fatalf("saved %s: cause %q closed_at %v", c.ID, c.CloseCause, c.ClosedAt)
		}
	}
	// A restart's restored entry keeps both.
	restored := closedTabStates(snap.Closed)
	for i, c := range restored {
		if c.closeCause != snap.Closed[i].CloseCause || !c.closedAt.Equal(snap.Closed[i].ClosedAt) {
			t.Fatalf("restored %s lost its close record: %+v", c.ID, c)
		}
	}
}

// The closed list keeps every entry up to the runaway guard; past it, the
// oldest is dropped and named in a WARN receipt, one per dropped tab.
func TestClosedTabRunawayGuardNamesEachDrop(t *testing.T) {
	var logs bytes.Buffer
	b := &browserWiring{log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	// Newest first, as the list is kept: t0 is the oldest.
	for i := browserlibrary.MaxClosedTabs - 2; i >= 0; i-- {
		b.closedTabs = append(b.closedTabs, browserTabState{ID: "t" + strconv.Itoa(i), URL: "https://t.test/?q=secret",
			reopenOrder: uint64(i + 1), closeCause: "operator_close", closedAt: time.Unix(int64(i), 0).UTC()})
	}
	b.persistence.reopenSequence = uint64(browserlibrary.MaxClosedTabs - 1)
	b.persistence.reopenSequence++
	b.insertClosedSnapshotLocked(browserTabState{ID: "fills", URL: "https://fills.test/",
		reopenOrder: b.persistence.reopenSequence, closeCause: "operator_close"})
	if len(b.closedTabs) != browserlibrary.MaxClosedTabs || logs.Len() != 0 {
		t.Fatalf("at the guard: %d entries, log %q", len(b.closedTabs), logs.String())
	}
	b.persistence.reopenSequence++
	b.insertClosedSnapshotLocked(browserTabState{ID: "newest", URL: "https://newest.test/",
		reopenOrder: b.persistence.reopenSequence, closeCause: "operator_close"})
	if len(b.closedTabs) != browserlibrary.MaxClosedTabs || b.closedTabs[0].ID != "newest" ||
		b.closedTabs[len(b.closedTabs)-1].ID != "t1" {
		t.Fatalf("guard kept %d entries, first %q last %q", len(b.closedTabs), b.closedTabs[0].ID, b.closedTabs[len(b.closedTabs)-1].ID)
	}
	out := logs.String()
	if strings.Count(out, "level=WARN") != 1 || !strings.Contains(out, "tab_id=t0") ||
		!strings.Contains(out, "close_cause=operator_close") || strings.Contains(out, "secret") {
		t.Fatalf("eviction receipt: %q", out)
	}
}
