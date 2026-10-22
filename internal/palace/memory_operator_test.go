package palace

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMemoryOperatorDurabilityBoundaries(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	create := seam.PalaceMemoryMutation{CommandID: "create-1", Database: "main", Action: "save", Memory: seam.PalaceMemory{
		MemoryType: "note", Subject: "Pinned source", Content: "original content",
	}}
	created, err := store.MutateMemory(ctx, create)
	if err != nil {
		t.Fatal(err)
	}
	if created.Replayed || created.Memory.ID < 1 {
		t.Fatalf("create receipt = %+v", created)
	}

	update := create
	update.CommandID = "update-1"
	update.ExpectedUpdatedAt = created.Memory.UpdatedAt
	update.Memory = created.Memory
	update.Memory.Content = "updated content"
	updated, err := store.MutateMemory(ctx, update)
	if err != nil {
		t.Fatal(err)
	}
	stale := update
	stale.CommandID = "stale-1"
	if _, err := store.MutateMemory(ctx, stale); err == nil {
		t.Fatal("stale compare-and-set unexpectedly succeeded")
	}

	reopened, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	replay, err := reopened.MutateMemory(ctx, update)
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Replayed || replay.Memory.Content != updated.Memory.Content {
		t.Fatalf("replay receipt = %+v", replay)
	}
	conflict := update
	conflict.Memory.Content = "changed payload"
	if _, err := reopened.MutateMemory(ctx, conflict); err == nil {
		t.Fatal("changed replay payload unexpectedly succeeded")
	}

	captured, err := reopened.CaptureInstruction(ctx, seam.PalaceInstructionCapture{
		Database: "main", MemoryID: updated.Memory.ID, ExpectedUpdatedAt: updated.Memory.UpdatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	edit := seam.PalaceMemoryMutation{CommandID: "instruction-edit", Database: "main", Action: "save",
		ExpectedUpdatedAt: updated.Memory.UpdatedAt, Memory: updated.Memory}
	edit.Memory.Content = "new source content"
	edited, err := reopened.MutateMemory(ctx, edit)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := reopened.ResolveInstruction(ctx, captured.Reference)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Content != "updated content" {
		t.Fatalf("captured instruction changed after source edit: %q", resolved.Content)
	}

	snapshot := filepath.Join(dir, "main.gob")
	backup := filepath.Join(dir, "main.gob.backup")
	if err := copyFile(snapshot, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: "main", Text: "", Limit: 10}); err == nil {
		t.Fatal("query succeeded with missing native snapshot")
	}
	unavailableSave := edit
	unavailableSave.CommandID = "save-while-unavailable"
	if _, err := reopened.MutateMemory(ctx, unavailableSave); err == nil {
		t.Fatal("save succeeded with missing native snapshot")
	}
	if _, err := os.Stat(snapshot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing snapshot was recreated: %v", err)
	}
	if err := copyFile(backup, snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: "main", Limit: 10}); err != nil {
		t.Fatalf("query did not recover after snapshot restore: %v", err)
	}

	blocker := snapshot + ".tmp"
	if err := os.Mkdir(blocker, 0o755); err != nil {
		t.Fatal(err)
	}
	snapshotBefore, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	wal := filepath.Join(dir, "main.gob.wal")
	walBefore, err := os.ReadFile(wal)
	if err != nil {
		t.Fatal(err)
	}
	incremental := edit
	incremental.CommandID = "incremental-1"
	incremental.ExpectedUpdatedAt = edited.Memory.UpdatedAt
	incremental.Memory = edited.Memory
	incremental.Memory.Content = "incremental persisted content"
	if _, err := reopened.MutateMemory(ctx, incremental); err != nil {
		t.Fatalf("ordinary mutation should append while the snapshot temp path is obstructed: %v", err)
	}
	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	snapshotAfter, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	walAfter, err := os.ReadFile(wal)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(snapshotBefore, snapshotAfter) || bytes.Equal(walBefore, walAfter) {
		t.Fatal("ordinary memory mutation did not leave snapshot intact and append its WAL")
	}
	current, err := reopened.ReadMemory(ctx, "main", updated.Memory.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Content != "incremental persisted content" {
		t.Fatalf("incremental write was not visible: %q", current.Content)
	}
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}
