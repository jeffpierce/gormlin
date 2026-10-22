package palace

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSavedMemoryAutoEmbeddingSurvivesReopenAndReportsVectorCommit(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	mutation := seam.PalaceMemoryMutation{CommandID: "save-auto-1", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "subject", Content: "body"}}
	saved, err := store.MutateMemory(ctx, mutation)
	if err != nil || saved.EmbeddingState != "queued" {
		t.Fatalf("save = %+v, %v", saved, err)
	}
	store, err = Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := store.MutateMemory(ctx, mutation)
	if err != nil || !replayed.Replayed || replayed.EmbeddingState != "queued" {
		t.Fatalf("replayed queue = %+v, %v", replayed, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case "/api/embed":
			fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.2,0.4,0.6]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "test-embed:latest", TimeoutSeconds: 10})
	owner := NewIndexService(ctx, store)
	defer owner.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		replayed, err = store.MutateMemory(ctx, mutation)
		if err != nil {
			t.Fatal(err)
		}
		if replayed.EmbeddingState == "indexed" {
			break
		}
		if replayed.EmbeddingState != "queued" || time.Now().After(deadline) {
			t.Fatalf("automatic embedding did not commit: %+v", replayed)
		}
		time.Sleep(10 * time.Millisecond)
	}
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("main")
	var vector []float32
	if err == nil {
		vector = append(vector, engine.Memories[saved.Memory.ID].Vector...)
	}
	store.mu.Unlock()
	if err != nil || len(vector) != 3 {
		t.Fatalf("indexed vector = %v, %v", vector, err)
	}
}

func TestAutomaticEmbeddingFailureDoesNotClaimIndexed(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	mutation := seam.PalaceMemoryMutation{CommandID: "save-failed-embed", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Content: "saved despite provider failure"}}
	saved, err := store.MutateMemory(ctx, mutation)
	if err != nil || saved.EmbeddingState != "queued" {
		t.Fatalf("save = %+v, %v", saved, err)
	}
	owner := NewIndexService(ctx, store) // no embedding profile configured
	defer owner.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		replay, err := store.MutateMemory(ctx, mutation)
		if err != nil {
			t.Fatal(err)
		}
		if replay.EmbeddingState == "failed" {
			if replay.EmbeddingCause == "" {
				t.Fatal("failed embedding omitted its cause")
			}
			break
		}
		if replay.EmbeddingState != "queued" || time.Now().After(deadline) {
			t.Fatalf("failure was not reported: %+v", replay)
		}
		time.Sleep(10 * time.Millisecond)
	}
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("main")
	var dimensions int
	if err == nil {
		dimensions = len(engine.Memories[saved.Memory.ID].Vector)
	}
	store.mu.Unlock()
	if err != nil || dimensions != 0 {
		t.Fatalf("failed embedding wrote vector dimensions=%d, %v", dimensions, err)
	}
}

func TestBackupStructureAccountsForPendingAutomaticEmbedding(t *testing.T) {
	plain := cloneSnapshot(nil)
	plain.Name = "main"
	queued := cloneSnapshot(plain)
	queued.AutoEmbeds[7] = autoEmbedJob{UpdatedAt: "2026-09-23T00:00:00Z", CommandID: "auto-7", State: "queued"}
	if structureDigestOf("main", plain) == structureDigestOf("main", queued) {
		t.Fatal("backup structure omitted the durable embedding queue")
	}
	if keys := compareCounts(countSnapshot(plain), countSnapshot(queued)); len(keys) != 1 || keys[0] != "auto_embeds" {
		t.Fatalf("backup queue difference = %v", keys)
	}
}
