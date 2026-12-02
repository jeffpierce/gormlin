package palace

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An embed whose state frame cannot be written logs the real OS error on its
// failure line, not only cause=snapshot_save_failed (walframes_review FOUND a:
// nothing is dropped on the floor).
func TestEmbedPersistFailureLogsTheRealError(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	var logs syncBuffer
	store, err := Open(ctx, dir, "main", slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: engineTestServer(t).URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	first := engineTestSave(t, store, "first", "first", "first body")

	wal := filepath.Join(dir, "main.gob.wal")
	if err := os.Chmod(wal, 0o444); err != nil {
		t.Fatal(err)
	}
	_, embedErr := store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: "embed-refused", Database: "main", MemoryID: first})
	if err := os.Chmod(wal, 0o644); err != nil {
		t.Fatal(err)
	}
	if embedErr == nil {
		t.Fatal("an embed whose journal could not be written succeeded")
	}
	var failure string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `msg="palace semantic embed"`) && strings.Contains(line, "outcome=failed") &&
			strings.Contains(line, "command_id=embed-refused") {
			failure = line
		}
	}
	if failure == "" {
		t.Fatalf("no failure line for the refused embed:\n%s", logs.String())
	}
	if !strings.Contains(failure, "cause=snapshot_save_failed") || !strings.Contains(failure, "error=") {
		t.Fatalf("the failure line does not carry the real error: %s", failure)
	}
}
