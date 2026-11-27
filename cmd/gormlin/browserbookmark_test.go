package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
)

func TestPrivateBookmarkRefusalReleasesBrowserMutex(t *testing.T) {
	b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	b.libraryStore = browserlibrary.NewStore(nil, nil)
	tab := &browserTabState{ID: "private", Handle: cef.Handle(1), URL: "https://private.test/", Private: true}
	b.tabs = map[cef.Handle]*browserTabState{tab.Handle: tab}
	b.activeHandle = tab.Handle

	result := make(chan error, 1)
	go func() {
		result <- b.addBookmarkContext(context.Background(), "browser_chrome")
	}()

	select {
	case err := <-result:
		if err == nil || err.Error() != "a private tab can't be bookmarked" {
			t.Fatalf("addBookmarkContext returned %v, want private-tab refusal", err)
		}
	case <-time.After(time.Second):
		t.Fatal("private bookmark refusal did not return within one second")
	}
	if !b.mu.TryLock() {
		t.Fatal("browser mutex is still locked after the refusal")
	}
	b.mu.Unlock()
}
