package library_test

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The operator removes a visited page and a bookmark, then clears all history.
// Only the exact address goes, every visit to it goes, and a cold store (new
// process) sees the same result.
func TestOperatorRemovesBookmarkAndHistory(t *testing.T) {
	ctx := context.Background()
	p, err := palace.Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	h, err := homes.Open(t.TempDir(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	s := library.NewStore(h, p)
	now := time.Now().UTC()
	var entries []seam.BrowserHistoryEntry
	for i := 0; i < 3; i++ {
		entries = append(entries, seam.BrowserHistoryEntry{ID: fmt.Sprintf("a%d", i), URL: "https://a.example/secret", ObservedAt: now.Add(time.Duration(i) * time.Second)})
	}
	entries = append(entries, seam.BrowserHistoryEntry{ID: "b0", URL: "https://a.example/secret/other", ObservedAt: now.Add(10 * time.Second)})
	if err := s.SaveHistory(ctx, entries); err != nil {
		t.Fatal(err)
	}
	n, err := s.RemoveHistoryURL(ctx, "https://a.example/secret")
	if err != nil || n != 3 {
		t.Fatalf("removed %d, %v", n, err)
	}
	cold := library.NewStore(h, p)
	hist, _, err := cold.LoadHistory(ctx)
	if err != nil || len(hist) != 1 || hist[0].ID != "b0" {
		t.Fatal(hist, err)
	}
	if n, err = cold.ClearHistory(ctx); err != nil || n != 1 {
		t.Fatalf("cleared %d, %v", n, err)
	}
	if hist, _, _ = cold.LoadHistory(ctx); len(hist) != 0 {
		t.Fatal(hist)
	}
	if _, _, err = s.ToggleBookmark(ctx, "https://a.example/x", "A"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RemoveBookmark(ctx, "https://a.example/nope"); err == nil {
		t.Fatal("removing a missing bookmark must fail with its cause")
	}
	if _, err = s.RemoveBookmark(ctx, "https://a.example/x"); err != nil {
		t.Fatal(err)
	}
	if snap, err := cold.Load(ctx); err != nil || len(snap.Bookmarks) != 0 {
		t.Fatal(snap.Bookmarks, err)
	}
}
