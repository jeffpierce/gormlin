//go:build ceftrustedinput && windows

package main

import (
	"testing"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// gormlin_bugs:588 witness: a DevTools observer callback owns the browser
// reference CEF passes it and must release it. AX callbacks count each
// release and whether it freed CEF's per-call wrapper (its last reference);
// equal counts show every reference was the callback's own, so before the
// fix nothing ever freed them (internal/browser/cef/browser_ref_witness.go).

type browserRefHold struct {
	label  string
	tabID  string
	handle cef.Handle
	index  int
}

func holdBrowserRef(t *testing.T, w privateBrowserWitness, label, tabID string) browserRefHold {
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
	index, err := w.host.HoldBrowserRefForWitness(handle)
	if err != nil {
		t.Fatal(err)
	}
	// Runs before the host shuts down (cleanups run last-registered first).
	t.Cleanup(func() {
		if err := w.host.ReleaseBrowserRefForWitness(index); err != nil {
			t.Error(err)
		}
	})
	return browserRefHold{label: label, tabID: tabID, handle: handle, index: index}
}

// closeAndProbeBrowserRefs closes the held tabs, then reports whether anything
// besides the witness still holds each closed browser (has_one_ref). It only
// logs: other shim callbacks (display, load, request and keyboard handlers)
// do not release their browser references either, so every closed page
// browser stays referenced, with or without an AX read.
func closeAndProbeBrowserRefs(t *testing.T, w privateBrowserWitness, holds ...browserRefHold) {
	t.Helper()
	for _, hold := range holds {
		if _, err := w.browser.closeTab(w.ctx, hold.tabID); err != nil {
			t.Fatalf("close the %s tab: %v", hold.label, err)
		}
	}
	started := time.Now()
	states := make([]cef.BrowserRefState, len(holds))
	for deadline := started.Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		pending := 0
		for i, hold := range holds {
			if states[i] == cef.BrowserRefSole {
				continue
			}
			state, err := w.host.BrowserRefForWitness(hold.index, hold.handle)
			if err != nil {
				t.Fatal(err)
			}
			if states[i] = state; state != cef.BrowserRefSole {
				pending++
			}
		}
		if pending == 0 || time.Now().After(deadline) {
			break
		}
	}
	for i, hold := range holds {
		t.Logf("browser ref after close: %s tab (handle %d): %s within %d ms", hold.label, hold.handle,
			states[i], time.Since(started).Milliseconds())
	}
	released, last, err := w.host.AXBrowserRefsForWitness()
	t.Logf("AX observer callbacks released %d browser references; %d of those releases freed CEF's wrapper", released, last)
	if err != nil || released == 0 || last != released {
		t.Errorf("AX observer browser references: released=%d freed_wrapper=%d err=%v", released, last, err)
	}
}
