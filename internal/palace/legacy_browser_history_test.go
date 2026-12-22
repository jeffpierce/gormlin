package palace

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const legacyWipeDB = "main"

func legacyWipeStore(t *testing.T, dir string, logs *strings.Builder) *Store {
	t.Helper()
	s, err := Open(context.Background(), dir, legacyWipeDB, slog.New(slog.NewTextHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func legacyWipeSubjects(t *testing.T, s *Store) string {
	t.Helper()
	rows, err := s.Recent(context.Background(), legacyWipeDB, 100)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, m := range rows {
		have[m.Subject] = true
	}
	out := ""
	for _, name := range []string{"old-visit", "note", "new-visit"} {
		if have[name] {
			out += name + " "
		}
	}
	return strings.TrimSpace(out)
}

func legacyWipeSave(t *testing.T, s *Store, kind, subject string) {
	t.Helper()
	if _, err := s.Set(context.Background(), legacyWipeDB, seam.PalaceMemory{MemoryType: kind, Subject: subject, Content: subject}); err != nil {
		t.Fatal(err)
	}
}

// A wipe that cannot be saved deletes nothing and is still owed after a
// restart; once it lands it takes only visits.
func TestLegacyHistoryWipeFailureLeavesItOwed(t *testing.T) {
	dir, logs := t.TempDir(), &strings.Builder{}
	s := legacyWipeStore(t, dir, logs)
	legacyWipeSave(t, s, "history", "old-visit")
	legacyWipeSave(t, s, "note", "note")
	blocked, restore := blockCheckpointRename(t)
	if err := s.ClearLegacyHistory(context.Background(), legacyWipeDB, "history"); !errors.Is(err, blocked) {
		t.Fatalf("wipe error = %v, want the blocked rename", err)
	}
	if got := legacyWipeSubjects(t, s); got != "old-visit note" {
		t.Fatalf("after a failed wipe: %q", got)
	}
	restore()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = legacyWipeStore(t, dir, logs)
	if err := s.ClearLegacyHistory(context.Background(), legacyWipeDB, "history"); err != nil {
		t.Fatal(err)
	}
	if got := legacyWipeSubjects(t, s); got != "note" {
		t.Fatalf("after the retried wipe: %q", got)
	}
}

// A crash after the new snapshot landed but before the journal was reset
// leaves the old journal, whose frames saved the old visits. The restart must
// neither bring them back nor run the wipe on newer visits.
func TestLegacyHistoryWipeSurvivesCrashBeforeJournalReset(t *testing.T) {
	dir, logs := t.TempDir(), &strings.Builder{}
	s := legacyWipeStore(t, dir, logs)
	legacyWipeSave(t, s, "history", "old-visit")
	legacyWipeSave(t, s, "note", "note")
	journal, err := os.ReadFile(journalPath(dir, legacyWipeDB))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ClearLegacyHistory(context.Background(), legacyWipeDB, "history"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(journalPath(dir, legacyWipeDB), journal, 0o600); err != nil {
		t.Fatal(err)
	}
	s = legacyWipeStore(t, dir, logs)
	if got := legacyWipeSubjects(t, s); got != "note" {
		t.Fatalf("after the crash: %q", got)
	}
	legacyWipeSave(t, s, "history", "new-visit")
	if err := s.ClearLegacyHistory(context.Background(), legacyWipeDB, "history"); err != nil {
		t.Fatal(err)
	}
	if got := legacyWipeSubjects(t, s); got != "note new-visit" {
		t.Fatalf("after the next start: %q", got)
	}
	if n := strings.Count(logs.String(), "legacy browser history cleared"); n != 1 {
		t.Fatalf("wipe receipts = %d, want 1", n)
	}
}
