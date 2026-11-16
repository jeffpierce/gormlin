package palace

// Regression check for the per-caller index command key: a second agent that
// reuses another agent's start command_id once got the first agent's finished
// run back, so the memory it had just saved was never indexed.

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

func TestTwoPrincipalsSameIndexCommandIDEachGetTheirOwnRun(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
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

	start := seam.PalaceIndexStart{CommandID: "idx-1", Database: "main", Mode: "all"}
	first, err := owner.StartIndex(writerCtx(faceCodex), start)
	if err != nil || first.Total != 0 || first.State != seam.PalaceIndexState(indexStateCompleted) {
		t.Fatalf("first start on an empty database = %+v, %v", first, err)
	}
	saved, err := store.MutateMemory(writerCtx(primeAgent), saveMutation("after-first"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := owner.StartIndex(writerCtx(primeAgent), start)
	if err != nil || second.RunID == first.RunID || second.Total != 1 {
		t.Fatalf("second caller reusing the command_id got %+v (first run %q): %v", second, first.RunID, err)
	}
	settled := waitIndexRunSettled(t, owner, second.RunID)
	if settled.State != seam.PalaceIndexState(indexStateCompleted) || settled.Succeeded != 1 {
		t.Fatalf("second caller's run settled as %+v, want completed with its one memory embedded", settled)
	}
	memory, err := store.Get(ctx, "main", saved.Memory.ID)
	if err != nil || len(memory.Vector) == 0 {
		t.Fatalf("the memory saved after the first run was not indexed: vector=%d err=%v", len(memory.Vector), err)
	}

	// The first caller's retry of its own command still replays its own run.
	retry, err := owner.StartIndex(writerCtx(faceCodex), start)
	if err != nil || retry.RunID != first.RunID {
		t.Fatalf("first caller's retry = %+v, %v; want its own run %q replayed", retry, err, first.RunID)
	}
}

// waitIndexRunSettled polls the run's status until it leaves the live states.
func waitIndexRunSettled(t *testing.T, owner *IndexService, runID string) seam.PalaceIndexRun {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, err := owner.ReadIndex(context.Background(), seam.PalaceIndexQuery{Database: "main", RunID: runID})
		if err != nil {
			t.Fatalf("read index run %q: %v", runID, err)
		}
		if status.Run != nil && !stateIsLive(string(status.Run.State)) {
			return *status.Run
		}
		if time.Now().After(deadline) {
			t.Fatalf("index run %q did not settle: %+v", runID, status.Run)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
