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

// A long entry embeds because the request serves the model at its declared
// context; the declared context is read once per digest and receipted; an
// entry beyond it stays refused under its own cause.
func TestEmbeddingServesModelAtDeclaredContext(t *testing.T) {
	var shows, tags atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			tags.Add(1)
			fmt.Fprintf(w, `{"models":[{"name":"fixture:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case "/api/show":
			shows.Add(1)
			fmt.Fprint(w, `{"model_info":{"general.architecture":"fx","fx.context_length":1000}}`)
		case "/api/embed":
			var request struct {
				Input   string `json:"input"`
				Options *struct {
					NumCtx int64 `json:"num_ctx"`
				} `json:"options"`
			}
			_ = json.NewDecoder(r.Body).Decode(&request)
			served := int64(100) // the provider's small default
			if request.Options != nil {
				served = request.Options.NumCtx
			}
			if int64(len(request.Input)) > served {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":"the input length exceeds the context length"}`)
				return
			}
			fmt.Fprint(w, `{"model":"fixture:latest","embeddings":[[1,0]]}`)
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
	for i := 0; i < 2; i++ {
		if _, _, err := store.generateEmbeddings(context.Background(), []string{strings.Repeat("x", 500)}); err != nil {
			t.Fatalf("long entry within the declared context must embed: %v", err)
		}
	}
	if tags.Load() != 1 || shows.Load() != 1 || strings.Count(logs.String(), "palace embedding model context") != 1 {
		t.Fatalf("model reads = tags:%d show:%d, want one digest observation and one /api/show per digest", tags.Load(), shows.Load())
	}
	_, _, err = store.generateEmbeddings(context.Background(), []string{strings.Repeat("x", 5000)})
	if err == nil || !strings.Contains(err.Error(), "longer than the embedding model's context") {
		t.Fatalf("over-context entry must be refused with the visible state: %v", err)
	}
	out := logs.String()
	for _, want := range []string{"model_context_tokens=1000", "provider_error=", "embedding_input_exceeds_context"} {
		if !strings.Contains(out, want) {
			t.Fatalf("refusal receipt lacks %q:\n%s", want, out)
		}
	}
}
