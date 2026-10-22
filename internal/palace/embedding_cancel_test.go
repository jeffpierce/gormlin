package palace

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGenerateEmbeddingCanceledBeforeConfigReadKeepsCancellationCause(t *testing.T) {
	store, err := Open(context.Background(), t.TempDir(), "fixture", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	readerCalled := false
	store.SetEmbeddingConfigReader(func(context.Context) (EmbeddingConfig, error) {
		readerCalled = true
		return EmbeddingConfig{}, errors.New("config reader observed cancellation")
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = store.generateEmbedding(ctx, "bounded fixture input")
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeCancelled || typed.UnderlyingCause.Type != "embedding_cancelled" {
		t.Fatalf("error = %#v, want typed cancellation with embedding_cancelled cause", err)
	}
	if readerCalled {
		t.Fatal("configuration reader ran after the request context was already canceled")
	}
}
