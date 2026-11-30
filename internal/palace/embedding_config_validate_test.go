package palace

// The embedder's half of the shared memory_embedding_timeout contract
// (seam.PalaceEmbeddingTimeout, senior re-review of 3707bd181). The same
// boundary is pinned at the Admin save door in
// internal/config/embedding_timeout_contract_test.go.

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEmbeddingConfigAcceptsExactlyTheSharedTimeoutContract(t *testing.T) {
	limit := seam.MaxPalaceEmbeddingTimeoutSeconds
	cfg := EmbeddingConfig{OllamaURL: "http://127.0.0.1:11434", Model: "fixture:latest", TimeoutSeconds: int(limit)}
	_, timeout, err := validateEmbeddingConfig(cfg)
	if err != nil || timeout != time.Duration(limit)*time.Second {
		t.Fatalf("largest representable timeout = (%v, %v), want it accepted as the operator's deadline", timeout, err)
	}
	cfg.TimeoutSeconds = int(limit) + 1
	if _, _, err := validateEmbeddingConfig(cfg); err == nil || typedCause(err) != "invalid_embedding_config" {
		t.Fatalf("unrepresentable timeout error = %v, want invalid_embedding_config", err)
	}
}
