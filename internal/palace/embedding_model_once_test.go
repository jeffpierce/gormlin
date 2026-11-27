package palace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Once the model has been observed for this process, an embedding is one HTTP
// request: POST /api/embed. It does not read /api/tags or /api/show again.
func TestEmbeddingWithKnownModelMakesExactlyOneRequest(t *testing.T) {
	var tags, shows, embeds atomic.Int32
	digest := strings.Repeat("c", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			tags.Add(1)
			fmt.Fprintf(w, "{\"models\":[{\"name\":\"fixture:latest\",\"digest\":\"sha256:%s\"}]}", digest)
		case "/api/show":
			shows.Add(1)
			fmt.Fprint(w, "{\"model_info\":{\"fx.context_length\":2048}}")
		case "/api/embed":
			embeds.Add(1)
			_ = json.NewEncoder(w).Encode(embeddingReply{Model: "fixture:latest", Embeddings: [][]float32{{1, 0}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	var logs bytes.Buffer
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 10})

	// The index-start path observes the model once; every later embedding reuses it.
	if _, _, err := store.generateEmbeddings(context.Background(), []string{"warm the model observation"}); err != nil {
		t.Fatal(err)
	}
	tags.Store(0)
	shows.Store(0)
	embeds.Store(0)

	_, profile, err := store.generateEmbeddings(context.Background(), []string{"one exact input"})
	if err != nil {
		t.Fatal(err)
	}
	if tags.Load() != 0 || shows.Load() != 0 || embeds.Load() != 1 {
		t.Fatalf("provider calls for one embedding: tags=%d show=%d embed=%d, want 0/0/1", tags.Load(), shows.Load(), embeds.Load())
	}
	if profile.Model != "fixture:latest" || profile.ModelDigest != digest || profile.Dimensions != 2 {
		t.Fatalf("profile = %+v, want the observed model, digest and response dimensions", profile)
	}
	out := logs.String()
	for _, want := range []string{"palace embedding request", "stage=complete", "outcome=observed", "cause=", "elapsed_ms="} {
		if !strings.Contains(out, want) {
			t.Fatalf("embedding receipt lacks %q:\n%s", want, out)
		}
	}
}
