package palace

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWhiffEmbedBatchUsesOneOrderedStoreRequest(t *testing.T) {
	var tags, embeds atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			tags.Add(1)
			fmt.Fprintf(w, `{"models":[{"name":"fixture:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case "/api/embed":
			embeds.Add(1)
			var request struct {
				Model     string   `json:"model"`
				Input     []string `json:"input"`
				KeepAlive string   `json:"keep_alive"`
				Truncate  bool     `json:"truncate"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if request.Model != "fixture:latest" || request.KeepAlive != "0" || request.Truncate ||
				!reflect.DeepEqual(request.Input, []string{"first bounded text", "second bounded text"}) {
				t.Errorf("request fields = %+v", request)
			}
			fmt.Fprint(w, `{"model":"fixture:latest","embeddings":[[1,0],[0,1]],"load_duration":1700000000}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 7, OllamaURL: server.URL, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 10})

	vectors, err := NewStoreWhiffEmbedder(store).EmbedBatch(context.Background(), []string{"first bounded text", "second bounded text"})
	if err != nil {
		t.Fatal(err)
	}
	if tags.Load() != 2 || embeds.Load() != 1 {
		t.Fatalf("provider calls: tags=%d embeds=%d, want 2 digest observations and one batched embed", tags.Load(), embeds.Load())
	}
	if !reflect.DeepEqual(vectors, [][]float32{{1, 0}, {0, 1}}) {
		t.Fatalf("vectors = %v, want response order preserved", vectors)
	}
}
