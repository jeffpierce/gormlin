package palace

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A backup copies Palace data byte for byte without copying backup sets.
func TestBackupCopiesTheDataRoot(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	if _, err := store.Set(ctx, "main", seam.PalaceMemory{Subject: "s", Content: "c"}); err != nil {
		t.Fatal(err)
	}
	first, err := store.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first.Path == second.Path || second.Files != first.Files {
		t.Fatalf("second backup copied the first one or reused its folder: %+v then %+v", first, second)
	}
	for _, name := range []string{"main.gob", "main.gob.wal", "_gormlin-meta.gob"} {
		live, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		copied, err := os.ReadFile(filepath.Join(second.Path, name))
		if err != nil || !bytes.Equal(live, copied) {
			t.Fatalf("%s was not copied exactly: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(second.Path, backupDirName)); err == nil {
		t.Fatal("the backup contains the backups folder")
	}
}

// One ambiguous journal write must not make the database unwritable: the next
// write reloads from disk and succeeds.
func TestWriteRecoversAfterAnUncertainJournal(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	first, err := store.Set(ctx, "main", seam.PalaceMemory{Subject: "one", Content: "a"})
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.markJournalUncertain("main", nil)
	store.mu.Unlock()
	second, err := store.Set(ctx, "main", seam.PalaceMemory{Subject: "two", Content: "b"})
	if err != nil {
		t.Fatalf("write after an uncertain journal outcome failed: %v", err)
	}
	for _, id := range []int64{first.ID, second.ID} {
		if _, err := store.Get(ctx, "main", id); err != nil {
			t.Fatalf("memory %d missing after recovery: %v", id, err)
		}
	}
}
