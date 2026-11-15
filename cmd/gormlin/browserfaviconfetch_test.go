package main

import (
	"context"
	"fmt"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"log/slog"
	"testing"
)

func TestFaviconSelectionCoalescesAndClearsRefusal(t *testing.T) {
	tab := &browserTabState{}
	b := &browserWiring{tabs: map[cef.Handle]*browserTabState{0: tab}, log: slog.Default()}
	b.favicons.running = 4 // hold the workers: reports may retain only latest metadata
	for i := 0; i < 200; i++ {
		b.observeFavicon(cef.Event{FaviconURL: fmt.Sprintf("https://example.com/%d.png", i)})
		if len(b.favicons.pending) != 1 {
			t.Fatal("superseded metadata was not coalesced")
		}
	}
	read := tab.faviconRequest
	tab.FaviconURL = cef.ReplaceFaviconAsset("", []byte("previous decoded PNG"))
	oldAsset := tab.FaviconURL
	b.applyFetchedFavicon(read, nil)
	if tab.FaviconURL != "" {
		t.Fatal("permanent refusal left stale icon")
	}
	b.applyFetchedFavicon(&faviconRead{ctx: context.Background(), source: read.source}, []byte("stale"))
	if tab.FaviconURL != "" {
		t.Fatal("late callback resurrected old selection")
	}
	b.mu.Lock()
	b.cancelFaviconReadLocked(tab)
	b.mu.Unlock()
	cef.ReplaceFaviconAsset(oldAsset, nil)
	if len(b.favicons.pending) != 0 {
		t.Fatal("closed selection remained queued")
	}
}

func TestFaviconReportValidation(t *testing.T) {
	for _, raw := range []string{"https://example.com/icon.png", "http://example.com/favicon.ico"} {
		if reason := validFaviconURL(raw); reason != "" {
			t.Fatalf("valid icon refused: %s", reason)
		}
	}
	for _, raw := range []string{"file:///private/icon.png", "data:image/png;base64,AA==", "javascript:alert(1)"} {
		if validFaviconURL(raw) == "" {
			t.Fatal("unsafe icon scheme admitted")
		}
	}
}

func TestFaviconStatusRetryable(t *testing.T) {
	for _, status := range []int{408, 425, 429, 500, 503} {
		if !faviconStatusRetryable(status) {
			t.Fatalf("retryable status %d refused", status)
		}
	}
	for _, status := range []int{200, 403, 404, 410} {
		if faviconStatusRetryable(status) {
			t.Fatalf("permanent status %d retried", status)
		}
	}
}
