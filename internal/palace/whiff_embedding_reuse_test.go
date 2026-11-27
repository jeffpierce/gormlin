package palace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWhiffEmbeddingReuseReturnsStoredVectorWithoutModelReads(t *testing.T) {
	var tags, posts atomic.Int32
	digest := strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			tags.Add(1)
			fmt.Fprintf(w, "{\"models\":[{\"name\":\"fixture:latest\",\"digest\":\"sha256:%s\"}]}", digest)
		case "/api/show":
			fmt.Fprint(w, "{\"model_info\":{\"fx.context_length\":1024}}")
		case "/api/embed":
			posts.Add(1)
			var request struct {
				Input json.RawMessage `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode input batch: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var inputs []string
			if len(request.Input) > 0 && request.Input[0] == '[' {
				if err := json.Unmarshal(request.Input, &inputs); err != nil {
					t.Errorf("decode input array: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
			} else {
				var input string
				if err := json.Unmarshal(request.Input, &input); err != nil {
					t.Errorf("decode input string: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				inputs = []string{input}
			}
			vectors := make([][]float32, len(inputs))
			for i := range inputs {
				vectors[i] = []float32{float32(i + 1), 1}
			}
			_ = json.NewEncoder(w).Encode(embeddingReply{Model: "fixture:latest", Embeddings: vectors})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	var logs bytes.Buffer
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := EmbeddingConfig{Revision: 4, OllamaURL: server.URL, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 10}
	store.SetEmbeddingConfigReader(func(context.Context) (EmbeddingConfig, error) { return cfg, nil })
	base := seam.WithWriter(context.Background(), seam.WriterStamp{OperationID: "whiff-reuse-fixture-op"})
	ctx := withWhiffEmbeddingCache(base)

	vectors, profile, err := store.generateEmbeddings(ctx, []string{"first exact text", "reused exact segment"})
	if err != nil || len(vectors) != 2 || profile.ModelDigest != digest {
		t.Fatalf("initial batch = vectors:%v profile:%+v err:%v", vectors, profile, err)
	}
	if tags.Load() != 1 || posts.Load() != 1 {
		t.Fatalf("initial batch calls: tags=%d posts=%d, want one model observation and one embed POST", tags.Load(), posts.Load())
	}
	reused, reusedProfile, err := store.generateEmbedding(ctx, "reused exact segment")
	if err != nil || reusedProfile != profile || !reflectVectorEqual(reused, vectors[1]) {
		t.Fatalf("exact reuse = %v profile:%+v err:%v", reused, reusedProfile, err)
	}
	if tags.Load() != 1 || posts.Load() != 1 {
		t.Fatalf("cache hit reached the provider: tags=%d posts=%d", tags.Load(), posts.Load())
	}
	if _, _, err := store.generateEmbedding(withWhiffEmbeddingCache(base), "reused exact segment"); err != nil {
		t.Fatal(err)
	}
	if tags.Load() != 1 || posts.Load() != 2 {
		t.Fatalf("new automatic lookup calls: tags=%d posts=%d, want no second model observation", tags.Load(), posts.Load())
	}
	if !strings.Contains(logs.String(), `"msg":"palace embedding cache hit"`) ||
		!strings.Contains(logs.String(), `"operation_id":"whiff-reuse-fixture-op"`) ||
		strings.Contains(logs.String(), "reused exact segment") {
		t.Fatalf("cache hit diagnostic missing correlation or exposed input: %s", logs.String())
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, err = store.generateEmbedding(cancelled, "reused exact segment")
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeCancelled || typed.UnderlyingCause.Type != "embedding_cancelled" {
		t.Fatalf("cancelled cache lookup error = %#v", err)
	}
	if tags.Load() != 1 || posts.Load() != 2 {
		t.Fatalf("cancelled cache lookup reached provider: tags=%d posts=%d", tags.Load(), posts.Load())
	}

	cfg.Revision++
	_, _, err = store.generateEmbedding(ctx, "reused exact segment")
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "embedding_profile_changed" {
		t.Fatalf("changed config error = %#v, want embedding_profile_changed", err)
	}
	if tags.Load() != 1 || posts.Load() != 2 {
		t.Fatalf("changed config bypassed the run profile: tags=%d posts=%d", tags.Load(), posts.Load())
	}
}

func reflectVectorEqual(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
