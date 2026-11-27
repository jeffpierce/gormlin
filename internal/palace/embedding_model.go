package palace

import (
	"context"
	"net/http"
)

// embeddingModel is what one /api/tags observation reported for the configured
// embedding model.
type embeddingModel struct {
	name   string
	digest string
}

// embeddingModelFor returns the model name and manifest digest for this endpoint
// and configured model. The digest is a vector's cohort stamp, not a check: it
// is observed at most once per process and every later embedding reuses it. A
// model re-pulled under the same tag is therefore reported after a restart, not
// on the next request (jeff:146: the per-request model checks are gone).
func (s *Store) embeddingModelFor(ctx context.Context, client *http.Client, endpoint, selected string) (embeddingModel, error) {
	key := endpoint + "\x00" + selected
	if cached, ok := s.embeddingModels.Load(key); ok {
		return cached.(embeddingModel), nil
	}
	name, digest, err := observeEmbeddingModel(ctx, client, endpoint, selected)
	if err != nil {
		return embeddingModel{}, err
	}
	model := embeddingModel{name: name, digest: digest}
	if actual, loaded := s.embeddingModels.LoadOrStore(key, model); loaded {
		return actual.(embeddingModel), nil
	}
	s.log.Info("palace embedding model observed", "module", "palace", "receipt", true, "requested_model", selected,
		"model", name, "model_digest", digest, "source", "ollama /api/tags",
		"effect", "every embedding request reuses this digest until Gormlin restarts")
	return model, nil
}
