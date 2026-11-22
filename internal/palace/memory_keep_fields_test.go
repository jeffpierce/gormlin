package palace

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An archive flip that omits keywords, tags and foundational keeps all three; an explicit empty list / false clears.
func TestMutateMemoryKeepFieldsOnArchiveFlip(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "kf-create", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "s", Content: "c", Keywords: []string{"k1", "k2"}, Tags: []string{"t1"}, Foundational: true}})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Memory.ID
	flip := seam.PalaceMemoryMutation{CommandID: "kf-flip", Database: "main", Action: "save", ExpectedUpdatedAt: created.Memory.UpdatedAt,
		KeepContent: true, KeepKeywords: true, KeepTags: true, KeepFoundational: true, Memory: seam.PalaceMemory{ID: id, Archived: true}}
	flipped, err := store.MutateMemory(ctx, flip)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := store.ReadMemory(ctx, "main", id)
	if !got.Archived || len(got.Keywords) != 2 || len(got.Tags) != 1 || !got.Foundational {
		t.Fatalf("after flip: %+v", got)
	}
	clear := seam.PalaceMemoryMutation{CommandID: "kf-clear", Database: "main", Action: "save", ExpectedUpdatedAt: flipped.Memory.UpdatedAt,
		KeepContent: true, KeepTags: true, Memory: seam.PalaceMemory{ID: id, Archived: true}} // keywords [] and foundational false are explicit
	if _, err := store.MutateMemory(ctx, clear); err != nil {
		t.Fatal(err)
	}
	got, _ = store.ReadMemory(ctx, "main", id)
	if len(got.Keywords) != 0 || len(got.Tags) != 1 || got.Foundational {
		t.Fatalf("after explicit clear: %+v", got)
	}
	bad := seam.PalaceMemoryMutation{CommandID: "kf-bad", Database: "main", Action: "save", KeepTags: true, Memory: seam.PalaceMemory{Subject: "x", Content: "y"}}
	if _, err := store.MutateMemory(ctx, bad); err == nil {
		t.Fatal("keep_tags on a create unexpectedly succeeded")
	}
}
