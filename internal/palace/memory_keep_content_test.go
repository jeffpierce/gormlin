package palace

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An update that omits content (KeepContent) keeps the stored body byte for byte.
func TestMutateMemoryKeepContentOnArchiveFlip(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("body é😀 ", 400)
	created, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: "keep-create", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "keep me", Content: body}})
	if err != nil {
		t.Fatal(err)
	}
	flip := seam.PalaceMemoryMutation{CommandID: "keep-flip", Database: "main", Action: "save", ExpectedUpdatedAt: created.Memory.UpdatedAt,
		KeepContent: true, Memory: seam.PalaceMemory{ID: created.Memory.ID, Archived: true}}
	if _, err := store.MutateMemory(ctx, flip); err != nil {
		t.Fatalf("archive flip without content: %v", err)
	}
	got, err := store.ReadMemory(ctx, "main", created.Memory.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != body || !got.Archived || got.Subject != "keep me" {
		t.Fatalf("after flip: archived=%v subject=%q content kept=%v (len %d want %d)", got.Archived, got.Subject, got.Content == body, len(got.Content), len(body))
	}
	// KeepContent on a create, or alongside content, is refused, never stored empty.
	bad := seam.PalaceMemoryMutation{CommandID: "keep-create-bad", Database: "main", Action: "save", KeepContent: true,
		Memory: seam.PalaceMemory{Subject: "x"}}
	if _, err := store.MutateMemory(ctx, bad); err == nil {
		t.Fatal("keep_content on a create unexpectedly succeeded")
	}
}
