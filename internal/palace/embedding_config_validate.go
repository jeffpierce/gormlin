package palace

import (
	"net/url"
	"strings"
	"time"
)

// maxEmbeddingTimeoutSeconds is the largest whole-second timeout that still fits
// in a positive time.Duration: beyond it a Duration overflows and would expire
// instantly. It bounds nonsense, not the operator's real selection.
const maxEmbeddingTimeoutSeconds int64 = (1<<63 - 1) / 1_000_000_000

func validateEmbeddingConfig(cfg EmbeddingConfig) (*url.URL, time.Duration, error) {
	base, err := url.Parse(cfg.OllamaURL)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" ||
		strings.TrimSpace(cfg.Model) == "" || cfg.TimeoutSeconds < 1 {
		return nil, 0, embeddingFailure("Palace embedding settings are invalid. Use an HTTP(S) Ollama URL without credentials, query or fragment, a model and positive timeout.", "invalid_embedding_config")
	}
	// The operator's memory_embedding_timeout is this request's only deadline.
	// Nothing here shortens it (jeff 2026-11-27 14:17, 14:58); the upper guard is
	// only the point where a Duration would overflow and expire instantly.
	if int64(cfg.TimeoutSeconds) > maxEmbeddingTimeoutSeconds {
		return nil, 0, embeddingFailure("Palace embedding settings are invalid. Use an HTTP(S) Ollama URL without credentials, query or fragment, a model and a timeout in seconds.", "invalid_embedding_config")
	}
	return base, time.Duration(cfg.TimeoutSeconds) * time.Second, nil
}
