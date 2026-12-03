//go:build ceftrustedinput && windows

package main

import (
	"testing"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// gormlin_bugs:588/591 witness: a CEF callback owns every reference CEF hands
// it and must release it. After a tab closes, the closed-browser watch
// (internal/browser/cef/shim_browser_watch.c) holds the slot's own reference
// and asks has_one_ref until nothing else holds the browser; a reference some
// callback kept leaves it "still referenced" until the watch's 10 s deadline.
// AX callbacks also count each release and whether it freed CEF's per-call
// wrapper (its last reference): equal counts show every reference was the
// callback's own (internal/browser/cef/browser_ref_witness.go).

type browserRefHold struct {
	label  string
	tabID  string
	handle cef.Handle
}

func trackBrowserRef(t *testing.T, w privateBrowserWitness, label, tabID string) browserRefHold {
	t.Helper()
	b := w.browser
	var handle cef.Handle
	b.mu.Lock()
	for h, tab := range b.tabs {
		if tab.ID == tabID {
			handle = h
		}
	}
	b.mu.Unlock()
	if state, err := w.host.BrowserRefForWitness(handle); err != nil || state != cef.BrowserRefOpen {
		t.Fatalf("track the %s tab (handle %d): state=%s err=%v", label, handle, state, err)
	}
	return browserRefHold{label: label, tabID: tabID, handle: handle}
}

// closeAndProbeBrowserRefs closes the tracked tabs, then waits for the watch
// to settle each closed browser: freed, or still referenced at its deadline.
func closeAndProbeBrowserRefs(t *testing.T, w privateBrowserWitness, holds ...browserRefHold) {
	t.Helper()
	for _, hold := range holds {
		if _, err := w.browser.closeTab(w.ctx, hold.tabID); err != nil {
			t.Fatalf("close the %s tab: %v", hold.label, err)
		}
	}
	probeClosedBrowserRefs(t, w, holds...)
}

// probeClosedBrowserRefs waits for the watch's verdict on already-closed tabs.
func probeClosedBrowserRefs(t *testing.T, w privateBrowserWitness, holds ...browserRefHold) {
	t.Helper()
	started := time.Now()
	states := make([]cef.BrowserRefState, len(holds))
	settled := make([]time.Duration, len(holds))
	for deadline := started.Add(12 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		pending := 0
		for i, hold := range holds {
			if settled[i] != 0 {
				continue
			}
			state, err := w.host.BrowserRefForWitness(hold.handle)
			if err != nil {
				t.Fatal(err)
			}
			if states[i] = state; state == cef.BrowserRefFreed || state == cef.BrowserRefKept {
				settled[i] = time.Since(started)
			} else {
				pending++
			}
		}
		if pending == 0 || time.Now().After(deadline) {
			break
		}
	}
	for i, hold := range holds {
		t.Logf("browser ref after close: %s tab (handle %d): %s within %d ms", hold.label, hold.handle,
			states[i], settled[i].Milliseconds())
		if states[i] != cef.BrowserRefFreed {
			t.Errorf("closed %s tab's browser was not freed: %s", hold.label, states[i])
		}
	}
}

// logAXBrowserRefs checks every AX observer browser reference was the
// callback's own.
func logAXBrowserRefs(t *testing.T, w privateBrowserWitness) {
	t.Helper()
	released, last, err := w.host.AXBrowserRefsForWitness()
	t.Logf("AX observer callbacks released %d browser references; %d of those releases freed CEF's wrapper", released, last)
	if err != nil || released == 0 || last != released {
		t.Errorf("AX observer browser references: released=%d freed_wrapper=%d err=%v", released, last, err)
	}
}
