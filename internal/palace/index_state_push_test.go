package palace

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type indexSink struct {
	mu   sync.Mutex
	seen []string
}

func (i *indexSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.seen = append(i.seen, string(topic)+"/"+scope)
}

// An index run saved by the service is pushed with its database as the scope, so the Memory page reads it when it moves.
func TestIndexRunSavesArePushed(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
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
	sink := &indexSink{}
	owner.SetStateChangeSink(sink)
	if _, err := owner.StartIndex(writerCtx(faceCodex), seam.PalaceIndexStart{CommandID: "idx-push", Database: "main", Mode: "all"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sink.mu.Lock()
		got := len(sink.seen)
		sink.mu.Unlock()
		if got > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.seen) == 0 || sink.seen[0] != "palace.index/main" {
		t.Fatalf("seen = %v, want a palace.index push scoped to the database", sink.seen)
	}
}

// Starting a run, a runtime failure and an unresolved database each push global_work with palace.index; the
// idempotent repeats (a status read re-marking the same database) push nothing, so a re-read cannot loop.
func TestIndexInMemoryStateAndGlobalWorkArePushed(t *testing.T) {
	store, err := Open(context.Background(), t.TempDir(), "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, store)
	owner := NewIndexService(context.Background(), store)
	defer owner.Close()
	sink := &indexSink{}
	owner.SetStateChangeSink(sink)
	want := func(label string, n int) {
		t.Helper()
		sink.mu.Lock()
		defer sink.mu.Unlock()
		if len(sink.seen) != n {
			t.Fatalf("%s: seen = %v, want %d pushes", label, sink.seen, n)
		}
	}
	owner.markRuntimeFailure("main", "r1", "boom")
	want("runtime failure", 2)
	owner.markRuntimeFailure("main", "r1", "boom")
	want("same failure again", 2)
	owner.markUnresolvedDatabase("main")
	want("unresolved", 4)
	owner.markUnresolvedDatabase("main")
	want("unresolved again", 4)
	owner.clearUnresolvedDatabase("main")
	want("cleared", 6)
	h := &indexWorkerHandle{runID: "r1"}
	owner.active["main"] = h
	owner.releaseHandle("main", h)
	want("released", 8)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.seen[0] != "palace.index/main" || sink.seen[1] != "global_work/" {
		t.Fatalf("seen = %v, want palace.index/main then global_work/", sink.seen)
	}
}
