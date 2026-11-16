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
	m, added, err := s.AddBookmark(ctx, "https://a.example/x", "A")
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
	_, added, err = s2.AddBookmark(ctx, "https://a.example/x", "A")
	if err != nil || added {
		t.Fatal(added, err)
	}
	b, _ := s2.Load(ctx)
	if len(b.Bookmarks) != 1 {
		t.Fatal(b.Bookmarks)
	}
	// A visit saved before visits were attributed loads as a person's visit; an
	// agent's visit keeps its agent and operation through a save and a cold load.
	old := `{"id":"h0","url":"https://old.example/","title":"Old","observed_at":"2026-11-01T10:00:00Z"}`
	writer := seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "browser_library"})
	if _, err := p.Set(writer, "history", seam.PalaceMemory{MemoryType: "history", Subject: "Old", Content: old,
		Keywords: []string{"history"}, Tags: []string{"history"}}); err != nil {
		t.Fatal(err)
	}
	agent := seam.BrowserHistoryEntry{ID: "h2", URL: "https://b.example/y", Title: "B", ObservedAt: time.Now().UTC(),
		StandingAgentID: "agent:prime:main", OperationID: "op-1"}
	if err := s2.SaveHistory(ctx, []seam.BrowserHistoryEntry{agent}); err != nil {
		t.Fatal(err)
	}
	hist, _, err = library.NewStore(h, p).LoadHistory(ctx)
	byID := map[string]seam.BrowserHistoryEntry{}
	for _, entry := range hist {
		byID[entry.ID] = entry
	}
	if err != nil || len(hist) != 3 || byID["h0"].Title != "Old" || byID["h0"].StandingAgentID != "" || byID["h1"].OperationID != "" ||
		byID["h2"].StandingAgentID != agent.StandingAgentID || byID["h2"].OperationID != agent.OperationID {
		t.Fatal(hist, err)
	}
}
