package main

import (
	"io"
	"log/slog"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// A tab whose current entry was reached by POST is saved on its last GET-reached
// URL, or the homepage, never on the POST result's address: a GET of that
// address (the restore or the closed-tab reopen) gets a 405.
func TestCaptureSessionNeverSavesPostReachedURL(t *testing.T) {
	const post = "https://login.example/tenant/fido/create"
	viaGet := &browserTabState{ID: "a", Handle: cef.Handle(1), URL: post}
	viaGet.noteAddressReplayable("https://login.example/form", false)
	viaGet.noteAddressReplayable(post, true)
	fresh := &browserTabState{ID: "b", Handle: cef.Handle(2), URL: post}
	fresh.noteAddressReplayable(post, true)
	plain := &browserTabState{ID: "c", Handle: cef.Handle(3), URL: "https://plain.example/"}
	plain.noteAddressReplayable("https://plain.example/", false)
	closed := *viaGet
	closed.ID = "d"
	b := &browserWiring{
		log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		tabs:     map[cef.Handle]*browserTabState{1: viaGet, 2: fresh, 3: plain},
		tabOrder: []cef.Handle{1, 2, 3}, closedTabs: []browserTabState{closed},
	}
	snap := b.captureSession("gormlin://home")
	want := []struct{ id, url, basis string }{
		{"a", "https://login.example/form", "last_get"},
		{"b", "gormlin://home", "homepage"},
		{"c", "https://plain.example/", "current"},
	}
	if len(snap.Tabs) != len(want) {
		t.Fatalf("saved %d tabs, want %d", len(snap.Tabs), len(want))
	}
	for i, w := range want {
		got := snap.Tabs[i]
		if got.ID != w.id || got.URL != w.url || got.RestoreBasis != w.basis {
			t.Errorf("tab %s saved as %q basis %q, want %q basis %q", got.ID, got.URL, got.RestoreBasis, w.url, w.basis)
		}
	}
	if len(snap.Closed) != 1 || snap.Closed[0].URL != "https://login.example/form" || snap.Closed[0].RestoreBasis != "last_get" {
		t.Errorf("closed tab saved as %+v, want the last GET URL", snap.Closed)
	}
}
