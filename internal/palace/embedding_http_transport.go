package palace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// sameEmbeddingModel compares the configured model name with the name the
// embedder reported for the reply, so "model" and "model:latest" are one
// identity. Nothing reads a manifest digest: there is no /api/tags request on
// the embedding path (jeff 2026-11-27 14:58).
func sameEmbeddingModel(a, b string) bool {
	return canonicalEmbeddingModel(a) == canonicalEmbeddingModel(b)
}

// canonicalEmbeddingModel is the one spelling of a model name that every
// comparison and grouping uses: Ollama's implicit ":latest" tag is dropped.
func canonicalEmbeddingModel(model string) string { return strings.TrimSuffix(model, ":latest") }

func embeddingContextError(err error) error {
	if errors.Is(err, context.Canceled) {
		return memoryError(seam.CodeCancelled, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "Palace embedding was cancelled.", "embedding_cancelled")
	}
	return embeddingFailure("Palace embedding timed out. The saved memory is unchanged.", "embedding_timeout")
}

// embeddingDialer opens the embedder's connection with no timer of its own.
// The request context, bounded by memory_embedding_timeout and cancelled by
// Stop, is the only bound on connecting, the TLS handshake and the reply alike;
// http.DefaultTransport's 30s dial and 10s handshake limits would otherwise end
// a slow connection before the operator's timeout did.
var embeddingDialer = &net.Dialer{KeepAlive: 30 * time.Second}

// embeddingResponseChecked runs after a reply is decoded and validated, just
// before the configured deadline is checked a last time. It does nothing in
// the product; a test uses it to let the deadline pass at that point.
var embeddingResponseChecked = func(context.Context) {}

func newEmbeddingTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = embeddingDialer.DialContext
	transport.TLSHandshakeTimeout = 0
	return transport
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
	resp, err = doEmbeddingRequest(ctx, client, req)
	if err != nil {
		if ctx.Err() != nil {
			return embeddingContextError(ctx.Err())
		}
		if ollamalocal.Is(ollamalocal.Check(target, err)) {
			return embeddingFailure(ollamalocal.Message, ollamalocal.Cause)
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
