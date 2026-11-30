package config

import "github.com/jeffpierce/gormlin/internal/seam"

// storedEmbeddingTimeoutClamp records a saved memory_embedding_timeout that the
// older save door accepted and the embedder cannot represent.
type storedEmbeddingTimeoutClamp struct {
	Stored    int
	Effective int
}

// clampStoredEmbeddingTimeout is the read-door migration for a timeout written
// while Admin and the embedder disagreed about which values are representable
// (senior re-review of 3707bd181). Refusing the stored value would make the
// saved configuration unreadable at startup; keeping it would make every
// embedding fail as invalid config. The operator asked for a timeout no
// shorter than the one saved, so it becomes the largest representable one, and
// the caller reports the change and writes the clamped value back.
func clampStoredEmbeddingTimeout(cfg *Config) *storedEmbeddingTimeoutClamp {
	if cfg == nil {
		return nil
	}
	stored := cfg.MemoryEmbeddingTimeout
	if _, ok := seam.PalaceEmbeddingTimeout(stored); ok || stored < 1 {
		// Zero keeps the stored-read default in policy_validation.go; a
		// negative value is still refused by validateBase.
		return nil
	}
	effective := int(seam.MaxPalaceEmbeddingTimeoutSeconds)
	cfg.MemoryEmbeddingTimeout = effective
	return &storedEmbeddingTimeoutClamp{Stored: stored, Effective: effective}
}
