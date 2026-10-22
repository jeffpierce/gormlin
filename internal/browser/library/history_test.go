package library

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func openHistoryTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "ledger.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range append(append(Migration().SQL, AnswerMigration().SQL...),
		`CREATE TABLE browser_library_answer_closes (answer_id TEXT PRIMARY KEY CHECK(length(answer_id)>0))`) {
		if _, err := tx.Exec(ctx, statement); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return NewStore(l), ctx
}

func historyEntry(id, url string, minute int) seam.BrowserHistoryEntry {
	return seam.BrowserHistoryEntry{ID: id, URL: url, Title: id, ObservedAt: time.Date(2026, 9, 20, 12, minute, 0, 0, time.UTC)}
}

func execLibrary(t *testing.T, store *Store, statement string) {
	t.Helper()
	tx, err := store.ledger.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(context.Background(), statement); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryFailurePreservesSessionAndRetriesWithoutLoss(t *testing.T) {
	store, ctx := openHistoryTestStore(t)
	original := historyEntry("original", "https://one.example", 1)
	newEntry := historyEntry("new", "https://two.example", 2)
	if err := store.SaveSession(ctx, Snapshot{Tabs: []seam.BrowserTab{{ID: "tab", URL: original.URL}}, ActiveID: "tab", Bookmarks: []seam.BrowserBookmark{{ID: "bookmark", URL: original.URL, Title: "one", CreatedAt: original.ObservedAt}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveHistory(ctx, []seam.BrowserHistoryEntry{original}); err != nil {
		t.Fatal(err)
	}
	execLibrary(t, store, `INSERT INTO browser_library_history(entry_id,url,title,observed_at) VALUES('bad','https://bad.example','bad','not-a-timestamp')`)
	loaded, err := store.Load(ctx)
	if err != nil || loaded.HistoryReadError == nil {
		t.Fatalf("Load = (%+v,%v), want usable session and history error", loaded, err)
	}
	if len(loaded.Tabs) != 1 || len(loaded.Bookmarks) != 1 || len(loaded.History) != 0 {
		t.Fatalf("Load retained session = tabs %d bookmarks %d history %d", len(loaded.Tabs), len(loaded.Bookmarks), len(loaded.History))
	}
	if err := store.SaveSession(ctx, Snapshot{Tabs: []seam.BrowserTab{{ID: "tab2", URL: "https://changed.example"}}, ActiveID: "tab2"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveHistory(ctx, []seam.BrowserHistoryEntry{newEntry}); err != nil {
		t.Fatal(err)
	}
	execLibrary(t, store, `UPDATE browser_library_history SET observed_at='2026-09-20T12:00:00Z' WHERE entry_id='bad'`)
	entries, err := store.LoadHistory(ctx)
	if err != nil || len(entries) != 3 {
		t.Fatalf("repaired LoadHistory = %d,%v, want original/new/corrupt rows", len(entries), err)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		seen[entry.ID] = true
	}
	if !seen[original.ID] || !seen[newEntry.ID] || !seen["bad"] {
		t.Fatalf("repaired history IDs = %#v", seen)
	}
	loaded, err = store.Load(ctx)
	if err != nil || loaded.HistoryReadError != nil || len(loaded.Tabs) != 1 || loaded.Tabs[0].ID != "tab2" {
		t.Fatalf("session after repair = (%+v,%v)", loaded, err)
	}
}

func TestHistoryTableUnavailableDoesNotBlockSessionSave(t *testing.T) {
	store, ctx := openHistoryTestStore(t)
	oldEntry, newEntry := historyEntry("old", "https://old.example", 1), historyEntry("new", "https://new.example", 2)
	if err := store.SaveHistory(ctx, []seam.BrowserHistoryEntry{oldEntry}); err != nil {
		t.Fatal(err)
	}
	execLibrary(t, store, `ALTER TABLE browser_library_history RENAME TO history_temporarily_unavailable`)
	if err := store.SaveSession(ctx, Snapshot{Tabs: []seam.BrowserTab{{ID: "tab", URL: newEntry.URL}}, ActiveID: "tab"}); err != nil {
		t.Fatalf("SaveSession with unavailable history: %v", err)
	}
	if loaded, err := store.Load(ctx); err != nil || loaded.HistoryReadError == nil || len(loaded.Tabs) != 1 {
		t.Fatalf("Load during unavailable history = (%+v,%v)", loaded, err)
	}
	if err := store.SaveHistory(ctx, []seam.BrowserHistoryEntry{newEntry}); err == nil {
		t.Fatal("history write succeeded while table unavailable")
	}
	execLibrary(t, store, `ALTER TABLE history_temporarily_unavailable RENAME TO browser_library_history`)
	if err := store.SaveHistory(ctx, []seam.BrowserHistoryEntry{newEntry}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.LoadHistory(ctx)
	if err != nil || len(entries) != 2 || entries[0].ID != oldEntry.ID || entries[1].ID != newEntry.ID {
		t.Fatalf("restored history = (%#v,%v)", entries, err)
	}
}

func TestSaveHistoryIdentityConflictRollsBackBatch(t *testing.T) {
	store, ctx := openHistoryTestStore(t)
	existing := historyEntry("same", "https://original.example", 1)
	if err := store.SaveHistory(ctx, []seam.BrowserHistoryEntry{existing}); err != nil {
		t.Fatal(err)
	}
	conflict := historyEntry("same", "https://retarget.example", 2)
	added := historyEntry("added", "https://added.example", 3)
	if err := store.SaveHistory(ctx, []seam.BrowserHistoryEntry{added, conflict}); err == nil {
		t.Fatal("SaveHistory conflict succeeded")
	}
	entries, err := store.LoadHistory(ctx)
	if err != nil || len(entries) != 1 || entries[0].ID != existing.ID || entries[0].URL != existing.URL {
		t.Fatalf("after conflict = (%#v,%v), want unchanged existing only", entries, err)
	}
}
