package palace

import (
	"context"
	"net/http"
	"strings"
)

// embeddingModelContext is the context length a model declares (/api/show
// model_info "<arch>.context_length"), kept with the model digest it was read
// for. Zero tokens means the model did not declare one; the request then
// carries no num_ctx and Ollama serves its own default.
type embeddingModelContext struct {
	tokens int64
	cause  string
}

// embeddingContextFor returns the declared context for this exact model
// digest, reading /api/show once per digest. A failed read is not cached.
func (s *Store) embeddingContextFor(ctx context.Context, client *http.Client, endpoint, name, digest string) (embeddingModelContext, bool) {
	if cached, ok := s.modelContexts.Load(digest); ok {
		return cached.(embeddingModelContext), false
	}
	var reply struct {
		ModelInfo map[string]any `json:"model_info"`
	}
	body := []byte(`{"model":` + jsonString(name) + `}`)
	if err := embeddingHTTP(ctx, client, "POST", endpoint+"/api/show", body, &reply); err != nil {
		return embeddingModelContext{cause: "show_unavailable"}, true
	}
	found := embeddingModelContext{cause: "context_length_not_declared"}
	for key, value := range reply.ModelInfo {
		number, ok := value.(float64)
		if ok && strings.HasSuffix(key, ".context_length") && number >= 1 {
			found = embeddingModelContext{tokens: int64(number), cause: "declared"}
			break
		}
	}
	s.modelContexts.Store(digest, found)
	return found, true
}
