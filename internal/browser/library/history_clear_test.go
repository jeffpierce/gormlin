package library_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type noSingleDelete struct{ library.Palace }

func (noSingleDelete) Delete(context.Context, string, int64) error {
	return errors.New("clear history deleted a single entry")
}

// Clear history takes every visit in one write, leaves other memories, and the
// visits stay gone after a restart.
func TestClearHistoryIsOneDelete(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	p, err := palace.Open(ctx, dir, "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	h, err := homes.Open(t.TempDir(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	s := library.NewStore(h, noSingleDelete{p})
	var entries []seam.BrowserHistoryEntry
	for i := range 3 {
		entries = append(entries, seam.BrowserHistoryEntry{ID: fmt.Sprintf("h%d", i), URL: "https://a.example/", ObservedAt: time.Now().UTC()})
	}
	if err := s.SaveHistory(ctx, entries); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Set(ctx, "history", seam.PalaceMemory{MemoryType: "note", Subject: "note", Content: "note"}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ClearHistory(ctx); err != nil || n != 3 {
		t.Fatalf("cleared %d, %v", n, err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if p, err = palace.Open(ctx, dir, "prime", slog.Default()); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	rows, err := p.Recent(ctx, "history", 100)
	if err != nil || len(rows) != 1 || rows[0].Subject != "note" {
		t.Fatalf("after a restart: %+v, %v", rows, err)
	}
}
