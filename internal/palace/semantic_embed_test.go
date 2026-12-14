package palace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEmbedMissingMemoryUsesMemoryNotFound(t *testing.T) {
	store, err := Open(context.Background(), t.TempDir(), "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	_, err = store.EmbedMemory(context.Background(), seam.PalaceEmbedRequest{CommandID: "missing", Database: "main", MemoryID: 999999})
	var got seam.TypedError
	if !errors.As(err, &got) || got.Code != seam.CodeProtocolUnqualified || got.Message != "memory 999999 does not exist in main" {
		t.Fatalf("embed missing id = %v", err)
	}
}

func TestExplicitEmbedEmbedsNewestVersionWhenMemoryIsSavedDuringProviderCall(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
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
	// The first vector is of "old body"; it must not be stored. The embed reads
	// the newest version and embeds that instead (gormlin:189).
	applied, err := store.EmbedMemory(ctx, in)
	current := <-edited
	wantHash := fmt.Sprintf("%x", sha256.Sum256([]byte("subject\ncurrent body")))
	if err != nil || applied.SkipCause != "" || applied.SourceUpdatedAt != current.Memory.UpdatedAt || applied.InputSHA256 != wantHash {
		t.Fatalf("embed across a save = %+v, %v", applied, err)
	}
	if !strings.Contains(logs.String(), "outcome=re_embedding_latest cause=memory_saved_during_embedding") {
		t.Fatal("re-embed did not record its cause")
	}
	if state, cause := autoEmbedState(store, in.MemoryID); state != "indexed" || cause != "" {
		t.Fatalf("current auto-embed job = %s, %s", state, cause)
	}
}
