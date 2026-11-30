package palace

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGenerateEmbeddingAlreadyCancelledStillReportsCancellation(t *testing.T) {
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	readerCalled := false
	store.SetEmbeddingConfigReader(func(context.Context) (EmbeddingConfig, error) {
		readerCalled = true
		return EmbeddingConfig{Revision: 1, OllamaURL: "http://127.0.0.1:9", Model: "fixture", TimeoutSeconds: 10}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = store.generateEmbedding(ctx, "bounded fixture input")
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeCancelled || typed.UnderlyingCause.Type != "embedding_cancelled" {
		t.Fatalf("error = %#v, want typed cancellation with embedding_cancelled cause", err)
	}
	if !readerCalled {
		t.Fatal("configuration was not read: the cancelled request should surface at the next operation that observes the context")
	}
}
