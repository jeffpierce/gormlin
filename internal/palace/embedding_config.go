package palace

import "context"

// ConfigureEmbedding records the authority profile used to capture the next
// semantic operation. Existing snapshots, IDs, vectors, and provenance stay
// untouched; each operation captures the current profile independently.
func (s *Store) ConfigureEmbedding(cfg EmbeddingConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.embedding = cfg
	s.log.Info("palace embedding profile loaded", "module", "palace", "model", cfg.Model, "preserves_vectors", true)
}

// SetEmbeddingConfigReader reads the common configuration at operation admission.
// Saving settings never rewrites vectors or starts a provider request.
func (s *Store) SetEmbeddingConfigReader(read func(context.Context) (EmbeddingConfig, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.embeddingReader = read
}

func (s *Store) embeddingRuntime(ctx context.Context) (EmbeddingConfig, chan struct{}, error) {
	s.mu.Lock()
	reader, cfg := s.embeddingReader, s.embedding
	if s.embeddingGate == nil {
		s.embeddingGate = make(chan struct{}, 2)
	}
	gate := s.embeddingGate
	s.mu.Unlock()
	if ctx != nil {
		if capture, ok := ctx.Value(capturedEmbeddingKey{}).(capturedEmbedding); ok {
			return capture.config, gate, nil
		}
	}
	if reader != nil {
		var err error
		cfg, err = reader(ctx)
		return cfg, gate, err
	}
	return cfg, gate, nil
}

func (s *Store) EmbeddingConfig() EmbeddingConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.embedding
}
