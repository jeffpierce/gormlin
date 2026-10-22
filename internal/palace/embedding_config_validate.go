package palace

import (
	"net/url"
	"strings"
	"time"
)

func validateEmbeddingConfig(cfg EmbeddingConfig) (*url.URL, time.Duration, error) {
	base, err := url.Parse(cfg.OllamaURL)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" ||
		strings.TrimSpace(cfg.Model) == "" || cfg.TimeoutSeconds < 1 {
		return nil, 0, embeddingFailure("Palace embedding settings are invalid. Use an HTTP(S) Ollama URL without credentials, query or fragment, a model and positive timeout.", "invalid_embedding_config")
	}
	return base, time.Duration(min(cfg.TimeoutSeconds, 600)) * time.Second, nil
}
