package main

import (
	"io"
	"log/slog"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A late BeforeClose after Close timed out must remove exactly one tab and
// leave a usable selected sibling. A later control acknowledgement must not
// add a second closed-tab entry or move selection again.
func TestReconcileLateBeforeCloseOnce(t *testing.T) {
	first := &browserTabState{ID: "first", Handle: cef.Handle(1), URL: "https://first.test/", Title: "First"}
	middle := &browserTabState{ID: "middle", Handle: cef.Handle(2), URL: "https://middle.test/", Title: "Middle"}
	last := &browserTabState{ID: "last", Handle: cef.Handle(3), URL: "https://last.test/", Title: "Last"}
	b := &browserWiring{
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		tabs: map[cef.Handle]*browserTabState{
			first.Handle: first, middle.Handle: middle, last.Handle: last,
		},
		tabOrder:     []cef.Handle{first.Handle, middle.Handle, last.Handle},
		activeHandle: last.Handle, activeTabID: last.ID,
		url: last.URL, title: last.Title, attached: true,
	}
	b.presentationMu.Lock()
	changed, err := b.reconcileClosedTabLocked(last.Handle, "before_close_event")
	b.presentationMu.Unlock()
	if !changed || err != nil { // native close reconciles; presentation has a separate asynchronous result
		t.Fatalf("first reconcile: changed=%v err=%v", changed, err)
	}
	if b.activeHandle != middle.Handle || b.activeTabID != middle.ID || b.url != middle.URL || !b.attached {
		t.Fatalf("selected successor inconsistent: handle=%d id=%q url=%q attached=%v", b.activeHandle, b.activeTabID, b.url, b.attached)
	}
	if len(b.tabOrder) != 2 || b.tabOrder[0] != first.Handle || b.tabOrder[1] != middle.Handle {
		t.Fatalf("tab order after close: %v", b.tabOrder)
	}
	if len(b.closedTabs) != 1 || b.closedTabs[0].ID != last.ID || b.observation.Revision != 1 {
		t.Fatalf("first close receipt state: closed=%v revision=%d", b.closedTabs, b.observation.Revision)
	}
	b.presentationMu.Lock()
	changed, err = b.reconcileClosedTabLocked(last.Handle, "close_ack")
	b.presentationMu.Unlock()
	if changed || err != nil || len(b.closedTabs) != 1 || b.observation.Revision != 1 {
		t.Fatalf("duplicate reconciliation changed state: changed=%v err=%v closed=%d revision=%d",
			changed, err, len(b.closedTabs), b.observation.Revision)
	}
}

func TestReconcileUnsolicitedFinalChildClose(t *testing.T) {
	only := &browserTabState{ID: "only", Handle: cef.Handle(4), URL: "https://only.test/"}
	b := &browserWiring{
		log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		tabs:         map[cef.Handle]*browserTabState{only.Handle: only},
		tabOrder:     []cef.Handle{only.Handle},
		activeHandle: only.Handle, activeTabID: only.ID,
		url: only.URL, attached: true,
	}
	b.presentationMu.Lock()
	changed, err := b.reconcileClosedTabLocked(only.Handle, "before_close_event")
	b.presentationMu.Unlock()
	if !changed || err != nil {
		t.Fatalf("final child reconciliation: changed=%v err=%v", changed, err)
	}
	if b.activeHandle != 0 || b.activeTabID != "" || b.attached || b.url != "" || len(b.tabOrder) != 0 || len(b.closedTabs) != 1 {
		t.Fatalf("final native close left stale state: handle=%d id=%q attached=%v url=%q order=%v closed=%v",
			b.activeHandle, b.activeTabID, b.attached, b.url, b.tabOrder, b.closedTabs)
	}
	if b.stateError == "" {
		t.Fatal("final native close did not give the operator a cause")
	}
}

func TestShutdownBeforeClosePreservesSavedTabs(t *testing.T) {
	only := &browserTabState{ID: "saved", Handle: cef.Handle(5), URL: "https://saved.test/"}
	b := &browserWiring{
		log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		tabs:         map[cef.Handle]*browserTabState{only.Handle: only},
		tabOrder:     []cef.Handle{only.Handle},
		activeHandle: only.Handle, activeTabID: only.ID,
		shuttingDown: true,
	}
	prepared := &browserClosePreparation{snapshot: library.Snapshot{Tabs: []seam.BrowserTab{{ID: only.ID, URL: only.URL}}, ActiveID: only.ID}}
	b.persistence.preparation = prepared
	b.presentationMu.Lock()
	changed, err := b.reconcileClosedTabLocked(only.Handle, "before_close_event")
	b.presentationMu.Unlock()
	if !changed || err != nil || len(b.tabOrder) != 0 || len(b.tabs) != 0 || len(b.closedTabs) != 1 {
		t.Fatalf("shutdown native close did not reconcile actual live state: changed=%v err=%v order=%v tabs=%d closed=%d",
			changed, err, b.tabOrder, len(b.tabs), len(b.closedTabs))
	}
	if len(prepared.snapshot.Tabs) != 1 || prepared.snapshot.Tabs[0].ID != only.ID || prepared.snapshot.ActiveID != only.ID {
		t.Fatal("native retirement changed the frozen restart snapshot")
	}
}
