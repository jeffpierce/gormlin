package palace

// engine_published_reload_test.go — the published engine's record of its
// files (gormlin_bugs:580): a change someone else made to the files is seen
// and reloaded exactly once, a view keeps the Generation it was acquired at,
// and the recorded Generation token is the one the files' bytes give.

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestExternalFileChangeIsReloadedOnce(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	var logs syncBuffer
	ours, err := Open(ctx, dir, "main", slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, ours)
	first := engineTestSave(t, ours, "ours-1", "ours", "written by this store")
	if _, err := ours.ReadMemory(ctx, "main", first); err != nil {
		t.Fatal(err)
	}
	// Someone else (a second Store on the same directory) appends a frame.
	theirs, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, theirs)
	second := engineTestSave(t, theirs, "theirs-1", "theirs", "written behind this store's back")
	for i := 0; i < 3; i++ {
		got, err := ours.ReadMemory(ctx, "main", second)
		if err != nil || got.Content != "written behind this store's back" {
			t.Fatalf("read %d of the external write = %+v, %v", i, got, err)
		}
	}
	const changed = "palace database files changed outside the store; engine reloaded"
	if n := strings.Count(logs.String(), changed); n != 1 {
		t.Fatalf("external change logged %d times, want once:\n%s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "changed_file=main.gob.wal") {
		t.Fatalf("the reload did not name the changed file:\n%s", logs.String())
	}
	// Equal bytes are an equal Generation token in any Store.
	mine, err := ours.CurrentGeneration(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	other, err := theirs.CurrentGeneration(ctx, "main")
	if err != nil || mine.Digest != other.Digest {
		t.Fatalf("two stores over the same bytes disagree: %q vs %q (%v)", mine.Digest, other.Digest, err)
	}
	if want := tokenOfFiles(t, dir, "main"); mine.Digest != want {
		t.Fatalf("recorded token %q is not the files' token %q", mine.Digest, want)
	}
}

// tokenOfFiles is the Generation token computed straight from the files.
func tokenOfFiles(t *testing.T, dir, database string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, database+".gob"))
	if err != nil {
		t.Fatal(err)
	}
	wal, err := os.ReadFile(journalPath(dir, database))
	present := err == nil
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return generationTokenFromBytes(raw, wal, present)
}

func TestViewKeepsItsGenerationAcrossASave(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	first := engineTestSave(t, store, "v-1", "before", "saved before the view")
	before, err := store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer before.Release()
	unchanged, err := store.CurrentGeneration(ctx, "main")
	if err != nil || unchanged != before.Generation() {
		t.Fatalf("an unchanged database moved its Generation: %+v vs %+v (%v)", unchanged, before.Generation(), err)
	}
	second := engineTestSave(t, store, "v-2", "after", "saved after the view")
	after, err := store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer after.Release()
	if _, ok := before.Memory(second); ok || before.MemoryCount() != 1 {
		t.Fatalf("a view taken before the save sees it (%d memories)", before.MemoryCount())
	}
	if _, ok := after.Memory(second); !ok || after.MemoryCount() != 2 {
		t.Fatalf("a view taken after the save does not see it (%d memories)", after.MemoryCount())
	}
	if _, ok := before.Memory(first); !ok {
		t.Fatal("the earlier view lost its own memory")
	}
	g1, g2 := before.Generation(), after.Generation()
	if g1.Digest == g2.Digest || g2.Sequence <= g1.Sequence {
		t.Fatalf("the save did not move the Generation: %+v -> %+v", g1, g2)
	}
	current, err := store.CurrentGeneration(ctx, "main")
	if err != nil || current != g2 {
		t.Fatalf("current Generation %+v, view after the save %+v (%v)", current, g2, err)
	}
	if want := tokenOfFiles(t, dir, "main"); g2.Digest != want {
		t.Fatalf("recorded token %q is not the files' token %q", g2.Digest, want)
	}
	// A checkpoint (an embed rewrites the snapshot) is recorded the same way.
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	if _, err := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: "v-embed", Database: "main", MemoryID: first}); err != nil {
		t.Fatal(err)
	}
	checkpointed, err := store.CurrentGeneration(ctx, "main")
	if err != nil || checkpointed.Digest == g2.Digest || checkpointed.Digest != tokenOfFiles(t, dir, "main") {
		t.Fatalf("checkpoint Generation %+v does not match its files (%v)", checkpointed, err)
	}
}
