package palace

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reuseWhiffEmbedding may satisfy only an exact text already embedded in the
// same automatic Run. Before returning it, this rechecks the full live config
// selection and observes the current model digest through the configured route.
func (s *Store) reuseWhiffEmbedding(caller context.Context, input string) ([]float32, seam.PalaceEmbeddingProfile, bool, error) {
	entry, ok := cachedWhiffEmbeddingFor(caller, input)
	if !ok {
		return nil, seam.PalaceEmbeddingProfile{}, false, nil
	}
	if caller.Err() != nil {
		return nil, entry.profile, true, embeddingContextError(caller.Err())
	}
	start := time.Now()
	cfg, gate, err := s.embeddingRuntime(caller)
	if err != nil {
		if caller.Err() != nil {
			return nil, entry.profile, true, embeddingContextError(caller.Err())
		}
		return nil, entry.profile, true, embeddingFailure("Palace embedding configuration is unavailable for cache validation.", "config_unavailable")
	}
	if caller.Err() != nil {
		return nil, entry.profile, true, embeddingContextError(caller.Err())
	}
	if cfg != entry.config {
		return nil, entry.profile, true, embeddingFailure("Embedding settings changed during this automatic Palace lookup.", "embedding_profile_changed")
	}
	base, timeout, err := validateEmbeddingConfig(cfg)
	if err != nil {
		return nil, entry.profile, true, err
	}
	ctx, cancel := context.WithTimeout(caller, timeout)
	defer cancel()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return nil, entry.profile, true, embeddingContextError(ctx.Err())
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	endpoint := strings.TrimRight(base.String(), "/")
	observedAt := time.Now()
	name, digest, err := observeEmbeddingModel(ctx, client, endpoint, cfg.Model)
	if err != nil {
		if ctx.Err() != nil {
			return nil, entry.profile, true, embeddingContextError(ctx.Err())
		}
		return nil, entry.profile, true, err
	}
	if ctx.Err() != nil {
		return nil, entry.profile, true, embeddingContextError(ctx.Err())
	}
	if !sameEmbeddingModel(name, entry.profile.Model) || digest != entry.profile.ModelDigest {
		return nil, entry.profile, true, embeddingFailure("The Ollama model changed during this automatic Palace lookup.", "model_replaced")
	}
	if entry.profile.ConfigRevision != cfg.Revision || entry.profile.InputScheme != embeddingInputScheme ||
		entry.profile.Dimensions != len(entry.vector) || !validEmbeddingVector(entry.vector) {
		return nil, entry.profile, true, embeddingFailure("The cached embedding does not match its captured profile.", "invalid_embedding_cache")
	}
	if err := checkCapturedEmbedding(ctx, entry.profile, true); err != nil {
		return nil, entry.profile, true, err
	}
	current, _, err := s.embeddingRuntime(ctx)
	if err != nil || current != cfg {
		if ctx.Err() != nil {
			return nil, entry.profile, true, embeddingContextError(ctx.Err())
		}
		return nil, entry.profile, true, embeddingFailure("Embedding settings changed during cache validation.", "embedding_profile_changed")
	}
	if ctx.Err() != nil {
		return nil, entry.profile, true, embeddingContextError(ctx.Err())
	}
	inputBytes, inputDigest := embeddingInputsFingerprint([]string{input})
	args := []any{"module", "palace", "config_revision", cfg.Revision, "requested_model", cfg.Model,
		"model", entry.profile.Model, "model_digest", entry.profile.ModelDigest, "dimensions", entry.profile.Dimensions,
		"input_bytes", inputBytes, "input_sha256", inputDigest, "keep_alive", cfg.KeepAlive,
		"cache_age_ms", time.Since(entry.stored).Milliseconds(), "validation_ms", time.Since(observedAt).Milliseconds(),
		"elapsed_ms", time.Since(start).Milliseconds(),
		"outcome", "validated_cache_hit", "stage", "model_digest_rechecked"}
	args = append(args, embeddingTraceArgs(ctx)...)
	if writer, ok := seam.WriterFrom(ctx); ok {
		args = append(args, "operation_id", writer.OperationID, "usage_attempt_id", writer.UsageAttemptID,
			"writer_model", writer.Model, "writer_route", writer.Route)
	}
	s.log.Log(context.Background(), slog.LevelInfo, "palace embedding cache hit", args...)
	return append([]float32(nil), entry.vector...), entry.profile, true, nil
}
