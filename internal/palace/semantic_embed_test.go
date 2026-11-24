package palace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestExplicitEmbedSkipsVectorWhenSavedMemoryChangesDuringProviderCall(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	mutation := seam.PalaceMemoryMutation{CommandID: "create", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "subject", Content: "old body"}}
	saved, err := store.MutateMemory(ctx, mutation)
	if err != nil {
		t.Fatal(err)
	}
	mutation.CommandID = "edit"
	mutation.Memory.ID = saved.Memory.ID
	mutation.Memory.Content = "current body"

	edited := make(chan seam.PalaceMemoryReceipt, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case "/api/embed":
			if len(edited) == 0 {
				receipt, err := store.MutateMemory(r.Context(), mutation)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				edited <- receipt
			}
			fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[1,0]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "test-embed:latest", TimeoutSeconds: 10})

	in := seam.PalaceEmbedRequest{CommandID: "embed", Database: "main", MemoryID: saved.Memory.ID}
	skipped, err := store.EmbedMemory(ctx, in)
	if err != nil || skipped.SkipCause != "updated_at_mismatch" || skipped.SourceUpdatedAt != saved.Memory.UpdatedAt || skipped.SavedAt != "" {
		t.Fatalf("stale embed = %+v, %v", skipped, err)
	}
	if !strings.Contains(logs.String(), "outcome=skipped cause=updated_at_mismatch") {
		t.Fatal("skip did not record its cause")
	}
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("main")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if len(engine.Memories[in.MemoryID].Vector) != 0 || len(engine.EmbeddingReceipts) != 0 || engine.AutoEmbeds[in.MemoryID].State != "queued" {
		t.Fatal("stale embed changed the vector, receipt, or replacement auto-embed job")
	}

	applied, err := store.EmbedMemory(ctx, in)
	current := <-edited
	wantHash := fmt.Sprintf("%x", sha256.Sum256([]byte("subject\ncurrent body")))
	if err != nil || applied.SkipCause != "" || applied.SourceUpdatedAt != current.Memory.UpdatedAt || applied.InputSHA256 != wantHash {
		t.Fatalf("current embed = %+v, %v", applied, err)
	}
	if state, cause := autoEmbedState(store, in.MemoryID); state != "indexed" || cause != "" {
		t.Fatalf("current auto-embed job = %s, %s", state, cause)
	}
}
