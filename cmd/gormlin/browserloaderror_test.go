package main

import (
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witnessed 2026-11-03: a restored tab with its server down showed the
// ERR_CONNECTION_REFUSED error page while the strip read "load cancelled
// (-3)", because the later aborted provisional load replaced the real failure.
func TestAbortedLoadKeepsCommittedFailure(t *testing.T) {
	const url = "http://127.0.0.1:8765/index.html"
	b := &browserWiring{activeHandle: 1}
	tab := &browserTabState{ID: "tab-1", Handle: 1}
	loadError := func(code int64) loadErrorReport {
		return b.applyLoadErrorLocked(tab, cef.Event{Handle: 1, Kind: cef.EventLoadError, LoadError: cef.LoadErrorInfo{Code: code, URL: url}})
	}
	loadError(-102)
	if r := loadError(-3); r.decision != "kept_committed_failure" || r.reported != -102 {
		t.Fatalf("abort after refused: %+v", r)
	}
	if want := "load failed: ERR_CONNECTION_REFUSED (-102) for " + url; tab.LoadError != want || tab.URL != url || b.url != url {
		t.Fatalf("strip %q url %q/%q, want %q at the failed address", tab.LoadError, tab.URL, b.url, want)
	}
	tab.LoadError, tab.loadErrorCode = "", 0 // a new commit (EventLoadStart)
	if r := loadError(-3); r.decision != "reported" || tab.LoadError != "load cancelled: ERR_ABORTED (-3) for "+url {
		t.Fatalf("abort over a committed page: %+v strip %q", r, tab.LoadError)
	}
	if r := loadError(-102); r.decision != "reported" || tab.loadErrorCode != -102 {
		t.Fatalf("real failure after an abort: %+v", r)
	}
}

// Witnessed 2026-11-03: reloading a saved page with its server down showed
// the error page, and the history entry's title became the error page's
// "127.0.0.1" until the next successful load.
func TestErrorPageTitleKeepsHistoryTitle(t *testing.T) {
	b := &browserWiring{activeHandle: 1, history: []seam.BrowserHistoryEntry{{ID: "e1", Title: "Opener test"}}}
	tab := &browserTabState{ID: "tab-1", Handle: 1, historyEntryID: "e1", Title: "Opener test"}
	title := func(text string) titleKept {
		return b.observeTitleLocked(tab, cef.Event{Handle: 1, Kind: cef.EventTitle, Title: text})
	}
	b.applyLoadErrorLocked(tab, cef.Event{Handle: 1, Kind: cef.EventLoadError, LoadError: cef.LoadErrorInfo{Code: -102, URL: "http://127.0.0.1:8765/index.html"}})
	if k := title("127.0.0.1"); k.entryID != "e1" || b.history[0].Title != "Opener test" || tab.Title != "127.0.0.1" {
		t.Fatalf("error page title: kept %+v history %q tab %q", k, b.history[0].Title, tab.Title)
	}
	tab.LoadError, tab.loadErrorCode = "", 0 // a new commit
	if k := title("Opener test 2"); k.entryID != "" || b.history[0].Title != "Opener test 2" {
		t.Fatalf("page title after commit: kept %+v history %q", k, b.history[0].Title)
	}
}
