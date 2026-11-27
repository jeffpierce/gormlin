package palace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// observeEmbeddingModel reports the name and manifest digest Ollama has for the
// configured model. It is reached from embeddingModelFor, at most once per
// process, and is the only /api/tags read on the embedding path.
func observeEmbeddingModel(ctx context.Context, client *http.Client, endpoint, selected string) (string, string, error) {
	var reply struct {
		Models []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
		} `json:"models"`
	}
	if err := embeddingHTTP(ctx, client, "GET", endpoint+"/api/tags", nil, &reply); err != nil {
		return "", "", err
	}
	for _, model := range reply.Models {
		if !sameEmbeddingModel(model.Name, selected) {
			continue
		}
		digest := strings.TrimPrefix(model.Digest, "sha256:")
		decoded, err := hex.DecodeString(digest)
		if err != nil || len(decoded) != sha256.Size {
			return "", "", embeddingFailure("Ollama did not report a valid model digest.", "invalid_model_digest")
		}
		return model.Name, strings.ToLower(digest), nil
	}
	return "", "", embeddingFailure("The configured embedding model is not installed on the selected Ollama endpoint.", "model_not_installed")
}

func sameEmbeddingModel(a, b string) bool {
	return strings.TrimSuffix(a, ":latest") == strings.TrimSuffix(b, ":latest")
}

func embeddingContextError(err error) error {
	if errors.Is(err, context.Canceled) {
		return memoryError(seam.CodeCancelled, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "Palace embedding was cancelled.", "embedding_cancelled")
	}
	return embeddingFailure("Palace embedding timed out. The saved memory is unchanged.", "embedding_timeout")
}

func embeddingHTTP(ctx context.Context, client *http.Client, method, target string, body []byte, out any) error {
	return embeddingHTTPWithLimit(ctx, client, method, target, body, int64(embeddingResponseLimit), out)
}

func embeddingHTTPWithLimit(ctx context.Context, client *http.Client, method, target string, body []byte, responseLimit int64, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return embeddingFailure("The embedding request could not be created.", "invalid_request")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	var resp *http.Response
	resp, err = client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return embeddingContextError(ctx.Err())
		}
		return embeddingFailure("The configured Ollama embedding endpoint could not be reached.", "embedding_transport")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if ctx.Err() != nil {
		return embeddingContextError(ctx.Err())
	}
	if err != nil || int64(len(raw)) > responseLimit {
		return embeddingFailure("The embedding response was unreadable or exceeded its size limit.", "embedding_response_bound")
	}
	if resp.StatusCode != http.StatusOK {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &failure)
		message := fmt.Sprintf("Ollama refused the embedding request (HTTP %d).", resp.StatusCode)
		cause := fmt.Sprintf("embedding_http_%d", resp.StatusCode)
		lower := strings.ToLower(failure.Error)
		if strings.Contains(lower, "context length") || strings.Contains(lower, "input length") || strings.Contains(lower, "too long") {
			message = "Not indexed by meaning: this text is longer than the embedding model's context. No truncated vector was saved."
			cause = embeddingInputTooLongCause
		}
		err := embeddingFailure(message, cause).(seam.TypedError)
		err.UnderlyingCause.Message = cause + ": " + boundedProviderError(failure.Error)
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return embeddingFailure("Ollama returned a malformed embedding response.", "embedding_invalid_json")
	}
	return nil
}
