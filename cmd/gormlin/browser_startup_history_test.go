package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type failingWipePalace struct {
	browserlibrary.Palace
	reads int
}

func (p *failingWipePalace) ClearLegacyHistory(context.Context, string, string) error {
	return errors.New("test: disk full")
}

func (p *failingWipePalace) Recent(ctx context.Context, database string, limit int) ([]seam.PalaceMemory, error) {
	p.reads++
	return p.Palace.Recent(ctx, database, limit)
}

// The step loop must show the wipe's own words, not its general line, and the
// old visits must not be read.
func TestBrowserStartupSaysWhyHistoryWipeFailed(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder
	log := slog.New(slog.NewTextHandler(&logs, nil))
	store, err := palace.Open(ctx, t.TempDir(), "gormlin", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pal := &failingWipePalace{Palace: store}
	b := newBrowserWiring(Gate{}, nil, log)
	b.libraryStore = browserlibrary.NewStore(h, pal)
	steps := []startupStep{{"library", false, func() error { return b.loadStartupLibrary(ctx) }}}
	if err := b.runStartupSteps(ctx, ctx, steps, false, startupArgs{}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("startup error = %v", err)
	}
	if b.reason != historyWipeFailed || b.attached {
		t.Fatalf("shown reason = %q, attached = %v", b.reason, b.attached)
	}
	if pal.reads != 0 || len(b.startupState.saved.History) != 0 || b.startupState.next != 0 {
		t.Fatalf("old visits read after a failed wipe: reads=%d next=%d", pal.reads, b.startupState.next)
	}
	if !strings.Contains(logs.String(), "disk full") {
		t.Fatalf("the cause is not in the log:\n%s", logs.String())
	}
}
