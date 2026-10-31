package library_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBookmarksAndHistoryLiveInPalace(t *testing.T) {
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
	m, added, err := s.ToggleBookmark(ctx, "https://a.example/x", "A")
	t.Log(m, added, err)
	if err != nil || !added {
		t.Fatal(err)
	}
	snap, err := s.Load(ctx)
	if err != nil || len(snap.Bookmarks) != 1 || snap.HistoryReadError != nil {
		t.Fatal(snap, err)
	}
	e := seam.BrowserHistoryEntry{ID: "h1", URL: "https://a.example/x", Title: "", ObservedAt: time.Now().UTC()}
	if err := s.SaveHistory(ctx, []seam.BrowserHistoryEntry{e}); err != nil {
		t.Fatal(err)
	}
	e.Title = "T"
	if err := s.SaveHistory(ctx, []seam.BrowserHistoryEntry{e}); err != nil {
		t.Fatal(err)
	}
	s2 := library.NewStore(h, p)
	hist, trunc, err := s2.LoadHistory(ctx)
	if err != nil || len(hist) != 1 || hist[0].Title != "T" || trunc {
		t.Fatal(hist, trunc, err)
	}
	e.Title = "T2"
	if err := s2.SaveHistory(ctx, []seam.BrowserHistoryEntry{e}); err != nil { // cold cache -> search
		t.Fatal(err)
	}
	hist, _, _ = s2.LoadHistory(ctx)
	if len(hist) != 1 || hist[0].Title != "T2" {
		t.Fatal(hist)
	}
	_, added, err = s2.ToggleBookmark(ctx, "https://a.example/x", "A")
	if err != nil || added {
		t.Fatal(added, err)
	}
	b, _ := s2.Load(ctx)
	if len(b.Bookmarks) != 0 {
		t.Fatal(b.Bookmarks)
	}
}
