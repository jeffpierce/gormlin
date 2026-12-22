package library_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLegacyHistoryMigrationOnCopiedPalace(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	open := func(dir string) *palace.Store {
		t.Helper()
		p, err := palace.Open(ctx, dir, "gormlin", log)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	closeStore := func(p *palace.Store) {
		t.Helper()
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
	visit := func(id string) seam.BrowserHistoryEntry {
		return seam.BrowserHistoryEntry{ID: id, URL: "https://example.test/shared",
			Title: "Example", ObservedAt: time.Now().UTC()}
	}
	sourceDir, copyDir := t.TempDir(), t.TempDir()
	source := open(sourceDir)
	// Both visits use the actual pre-#67 wire format, which has no Secure flag.
	err = library.NewStore(h, source).SaveHistory(ctx, []seam.BrowserHistoryEntry{
		visit("old-secure"), visit("old-ordinary"),
	})
	if err != nil {
		t.Fatal(err)
	}
	closeStore(source)
	if err := os.CopyFS(copyDir, os.DirFS(sourceDir)); err != nil {
		t.Fatal(err)
	}

	p := open(copyDir)
	s := library.NewStore(h, p)
	before, _, err := s.LoadHistory(ctx)
	if err != nil || len(before) != 2 {
		t.Fatalf("copied History before migration = %d visits, err = %v", len(before), err)
	}
	if err := s.MigrateLegacyHistory(ctx); err != nil {
		t.Fatal(err)
	}
	after, _, err := s.LoadHistory(ctx)
	if err != nil || len(after) != 0 {
		t.Fatalf("History after migration = %d visits, err = %v", len(after), err)
	}
	t.Log("first run removed both pre-cleanup visits (Secure and ordinary)")
	if err := s.SaveHistory(ctx, []seam.BrowserHistoryEntry{visit("new-ordinary")}); err != nil {
		t.Fatal(err)
	}
	closeStore(p)

	p = open(copyDir)
	defer closeStore(p)
	s = library.NewStore(h, p)
	if err := s.MigrateLegacyHistory(ctx); err != nil {
		t.Fatal(err)
	}
	after, _, err = s.LoadHistory(ctx)
	if err != nil || len(after) != 1 || after[0].ID != "new-ordinary" {
		t.Fatalf("History after restart = %+v, err = %v", after, err)
	}
	const receipt = `msg="legacy browser history cleared" module=browser receipt=true database=history removed=2 cause=legacy_secure_visits_share_history_with_ordinary_visits`
	if strings.Count(logs.String(), "legacy browser history cleared") != 1 || !strings.Contains(logs.String(), receipt) {
		t.Fatal("expected exactly one migration receipt reporting two removals")
	}
	t.Log(receipt)
	t.Log("second run removed zero visits and retained the visit saved after cleanup")
}
