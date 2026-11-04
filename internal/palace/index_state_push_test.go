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
