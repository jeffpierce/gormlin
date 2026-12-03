package palace

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// w2ctx2 review C2 residual: with the embedder down, the previous-turn whiff
// query's failed request is written at INFO (failure_level=supplement), through
// both Embed and EmbedBatch. An ordinary whiff request's failure is an INFO
// receipt too since wave 2 (the outage's one WARN is the caller's episode,
// embedding_http.go), without the supplement mark.
func TestSupplementEmbeddingFailureIsInfo(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := server.URL
	server.Close() // a closed port: the embedder is down

	var logs bytes.Buffer
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: url, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 2})

	supplement := NewStoreSupplementWhiffEmbedder(store)
	if _, err := supplement.EmbedBatch(context.Background(), []string{"the previous turn"}); err == nil {
		t.Fatal("embedding against a closed port succeeded")
	}
	if _, err := supplement.Embed("the previous turn"); err == nil {
		t.Fatal("embedding against a closed port succeeded")
	}
	quiet := logs.String()
	if strings.Contains(quiet, "level=WARN") || strings.Count(quiet, "failure_level=supplement") != 2 ||
		strings.Count(quiet, "level=INFO msg=\"palace embedding request\"") != 2 {
		t.Fatalf("supplement failures were not two INFO lines:\n%s", quiet)
	}

	logs.Reset()
	if _, err := NewStoreWhiffEmbedder(store).EmbedBatch(context.Background(), []string{"own query"}); err == nil {
		t.Fatal("embedding against a closed port succeeded")
	}
	if out := logs.String(); !strings.Contains(out, "level=INFO msg=\"palace embedding request\"") || strings.Contains(out, "failure_level") {
		t.Fatalf("an ordinary failed request was not an unmarked INFO receipt:\n%s", out)
	}
}
