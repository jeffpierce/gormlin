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

// Witnessed on Mac 11-06: Ollama answered 400 "the input length exceeds the
// context length" and the WARN receipt carried only embedding_http_400.
func TestEmbeddingFailureReceiptCarriesProviderText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/embed" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"the input length exceeds the context length"}`))
			return
		}
		w.Write([]byte(`{"models":[{"name":"fixture:latest","digest":"sha256:` + strings.Repeat("a", 64) + `"}]}`))
	}))
	defer server.Close()
	var logs bytes.Buffer
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "fixture:latest", KeepAlive: "0", TimeoutSeconds: 10})
	secret := "SECRET-INPUT-BODY"
	if _, _, err := store.generateEmbeddings(context.Background(), []string{secret}); err == nil {
		t.Fatal("want failure")
	}
	out := logs.String()
	if !strings.Contains(out, "the input length exceeds the context length") {
		t.Fatalf("receipt lacks the provider's text: %s", out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("receipt carries the input text: %s", out)
	}
}
