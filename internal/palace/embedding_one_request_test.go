package palace

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// One embedding is exactly one HTTP request to the embedder: POST /api/embed.
// Nothing reads /api/tags or /api/show - not on the first request, not on the
// second, not at index start (jeff 2026-11-27 14:58). The first request is
// counted too: there is no warm-up observation to pay for.
func TestOneEmbeddingMakesExactlyOneRequestEvenTheFirstTime(t *testing.T) {
	var tags, shows, embeds atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			tags.Add(1)
			http.NotFound(w, r)
		case "/api/show":
			shows.Add(1)
			http.NotFound(w, r)
		case "/api/embed":
			embeds.Add(1)
			_, _ = w.Write([]byte(`{"model":"fixture:latest","embeddings":[[1,0]]}`))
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

	for attempt := int32(1); attempt <= 2; attempt++ {
		_, profile, err := store.generateEmbeddings(context.Background(), []string{"one exact input"})
		if err != nil {
			t.Fatal(err)
		}
		if tags.Load() != 0 || shows.Load() != 0 || embeds.Load() != attempt {
			t.Fatalf("embedding %d calls: tags=%d show=%d embed=%d, want one embed POST and no model read",
				attempt, tags.Load(), shows.Load(), embeds.Load())
		}
		if profile.Model != "fixture:latest" || profile.ModelDigest != "" || profile.Dimensions != 2 {
			t.Fatalf("embedding %d profile = %+v, want the configured model and the response dimensions with no digest",
				attempt, profile)
		}
	}
	out := logs.String()
	for _, want := range []string{"palace embedding request", "stage=complete", "outcome=observed", "cause=", "elapsed_ms="} {
		if !strings.Contains(out, want) {
			t.Fatalf("embedding receipt lacks %q:\n%s", want, out)
		}
	}
}

// An entry longer than the embedder's own default context is refused by the
// embedder, and the refusal keeps its visible state: the cause names the over-
// context refusal and the provider message reaches the receipt. No num_ctx is
// requested, because nothing reads /api/show to learn one.
func TestEmbeddingOverContextRefusalKeepsVisibleCause(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"the input length exceeds the context length"}`))
	}))
	defer server.Close()

	var logs bytes.Buffer
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 10})

	_, _, err = store.generateEmbeddings(context.Background(), []string{strings.Repeat("x", 5000)})
	if err == nil || !strings.Contains(err.Error(), "longer than the embedding model's context") {
		t.Fatalf("over-context entry must be refused with the visible state: %v", err)
	}
	out := logs.String()
	for _, want := range []string{"provider_error=", embeddingInputTooLongCause} {
		if !strings.Contains(out, want) {
			t.Fatalf("refusal receipt lacks %q:\n%s", want, out)
		}
	}
}
