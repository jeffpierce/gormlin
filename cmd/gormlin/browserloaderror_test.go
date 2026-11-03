package main

import (
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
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
