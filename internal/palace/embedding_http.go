package palace

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const embeddingInputScheme = "subject+content-v2"
const embeddingResponseLimit = 2 << 20

func validEmbeddingVector(vector []float32) bool {
	if len(vector) == 0 || len(vector) > 65536 {
		return false
	}
	var norm float64
	for _, value := range vector {
		v := float64(value)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
		norm += v * v
	}
	return norm > 0 && !math.IsInf(norm, 0)
}

func embeddingFailure(message, cause string) error {
	return memoryError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, message, cause)
}

func (s *Store) generateEmbedding(ctx context.Context, input string) ([]float32, seam.PalaceEmbeddingProfile, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if vector, profile, handled, err := s.reuseWhiffEmbedding(ctx, input); handled {
		return vector, profile, err
	}
	vectors, profile, err := s.generateEmbeddings(ctx, []string{input})
	if err != nil {
		return nil, profile, err
	}
	return vectors[0], profile, nil
}

// generateEmbeddings is the one Store-owned Ollama path for one or many exact
// inputs. Multi-input calls use /api/embed's ordered input array in one POST;
// the captured index profile (or a pinned whiff profile) carries the model
// digest, and the two-slot gate surrounds the POST.
func (s *Store) generateEmbeddings(ctx context.Context, inputs []string) (vectors [][]float32, profile seam.PalaceEmbeddingProfile, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(inputs) == 0 {
		return [][]float32{}, profile, nil
	}
	callerContext := ctx
	start := time.Now()
	var cfg EmbeddingConfig
	var phases embeddingPhaseTimes
	var ollama embeddingRuntimeMetrics
	stage := "entry"
	modelContextTokens := int64(0)
	inputBytes, inputDigest := embeddingInputsFingerprint(inputs)
	configuredTimeoutMS := int64(0)
	callerDeadlineMS := int64(0)
	if deadline, ok := callerContext.Deadline(); ok {
		callerDeadlineMS = max(int64(0), time.Until(deadline).Milliseconds())
	}
	defer func() {
		outcome := "observed"
		level := slog.LevelInfo
		cause := ""
		providerError := ""
		if err != nil {
			outcome = "failed"
			level = slog.LevelWarn
		}
		var typed seam.TypedError
		if errors.As(err, &typed) {
			cause = typed.UnderlyingCause.Type
			if typed.UnderlyingCause.Message != cause {
				providerError = strings.TrimPrefix(typed.UnderlyingCause.Message, cause+": ")
			}
		}
		timeoutScope := "none"
		if cause == "embedding_timeout" || cause == "embedding_cancelled" {
			timeoutScope = "embedding_timeout"
			if errors.Is(callerContext.Err(), context.Canceled) {
				// Stop or shutdown cancelled the caller; nothing failed.
				timeoutScope, outcome, level = "caller_cancelled", "cancelled", slog.LevelInfo
			} else if errors.Is(callerContext.Err(), context.DeadlineExceeded) {
				timeoutScope = "caller_deadline"
			}
		}
		args := []any{"module", "palace", "config_revision", cfg.Revision, "requested_model", cfg.Model, "model", profile.Model,
			"model_digest", profile.ModelDigest, "dimensions", profile.Dimensions, "input_count", len(inputs), "input_bytes", inputBytes,
			"input_sha256", inputDigest, "keep_alive", cfg.KeepAlive, "stage", stage,
			"configured_timeout_ms", configuredTimeoutMS, "caller_deadline_remaining_ms", callerDeadlineMS, "timeout_scope", timeoutScope,
			"config_read_ms", phases.configRead.Milliseconds(), "gate_wait_ms", phases.gateWait.Milliseconds(),
			"model_lookup_ms", phases.modelLookup.Milliseconds(), "embed_post_ms", phases.embedPost.Milliseconds(),
			"ollama_total_ms", ollama.total.Milliseconds(),
			"ollama_load_ms", ollama.load.Milliseconds(), "ollama_prompt_eval_tokens", ollama.promptEvalTokens,
			"ollama_prompt_eval_ms", ollama.promptEval.Milliseconds(),
			"elapsed_ms", time.Since(start).Milliseconds(), "outcome", outcome, "cause", cause, "provider_error", providerError, "model_context_tokens", modelContextTokens}
		args = append(args, embeddingTraceArgs(ctx)...)
		if writer, ok := seam.WriterFrom(ctx); ok {
			args = append(args, "operation_id", writer.OperationID, "usage_attempt_id", writer.UsageAttemptID,
				"writer_model", writer.Model, "writer_route", writer.Route)
		}
		s.log.Log(context.Background(), level, "palace embedding request", args...)
	}()
	stage = "config_read"
	phaseStarted := time.Now()
	cfg, gate, err := s.embeddingRuntime(ctx)
	phases.configRead = time.Since(phaseStarted)
	if err != nil {
		return nil, profile, embeddingFailure("Palace embedding configuration is unavailable.", "config_unavailable")
	}
	pinnedConfig, pinnedProfile, pinned := pinWhiffEmbeddingProfile(ctx)
	capturedProfile, captured := capturedProfileFrom(ctx)
	switch {
	case captured:
		profile = capturedProfile
	case pinned:
		profile = pinnedProfile
		if cfg != pinnedConfig {
			return nil, profile, embeddingFailure("Embedding settings changed during this automatic Palace lookup.", "embedding_profile_changed")
		}
	default:
		profile.ConfigRevision, profile.InputScheme = cfg.Revision, embeddingInputScheme
	}
	stage = "settings_validation"
	base, timeout, validationErr := validateEmbeddingConfig(cfg)
	if validationErr != nil {
		return nil, profile, validationErr
	}
	configuredTimeoutMS = timeout.Milliseconds()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stage = "gate_wait"
	phaseStarted = time.Now()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		phases.gateWait = time.Since(phaseStarted)
		return nil, profile, embeddingContextError(ctx.Err())
	}
	phases.gateWait = time.Since(phaseStarted)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	endpoint := strings.TrimRight(base.String(), "/")
	name := profile.Model
	modelDigest := profile.ModelDigest
	if name == "" {
		stage = "model_lookup"
		phaseStarted = time.Now()
		observed, lookupErr := s.embeddingModelFor(ctx, client, endpoint, cfg.Model)
		phases.modelLookup = time.Since(phaseStarted)
		if lookupErr != nil {
			return nil, profile, lookupErr
		}
		name, modelDigest = observed.name, observed.digest
		profile.Model, profile.ModelDigest = name, modelDigest
	}
	stage = "model_context"
	phaseStarted = time.Now()
	modelContext, readNow := s.embeddingContextFor(ctx, client, endpoint, name, modelDigest)
	modelContextTokens = modelContext.tokens
	if readNow {
		s.log.Info("palace embedding model context", "module", "palace", "receipt", true, "model", name, "model_digest", modelDigest,
			"model_context_tokens", modelContext.tokens, "source", "ollama /api/show", "outcome", modelContext.cause,
			"effect", "embed requests set options.num_ctx to this value", "elapsed_ms", time.Since(phaseStarted).Milliseconds())
	}
	request := embeddingRequest{Model: name, Input: embeddingRequestInput(inputs), KeepAlive: cfg.KeepAlive}
	if modelContext.tokens > 0 {
		request.Options = &embeddingOptions{NumCtx: modelContext.tokens}
	}
	body, _ := json.Marshal(request)
	var reply embeddingReply
	stage = "embed_post"
	phaseStarted = time.Now()
	responseLimit := int64(embeddingResponseLimit)
	if len(inputs) > 1 {
		responseLimit = embeddingBatchResponseLimit
	}
	if err = embeddingHTTPWithLimit(ctx, client, "POST", endpoint+"/api/embed", body, responseLimit, &reply); err != nil {
		phases.embedPost = time.Since(phaseStarted)
		return nil, profile, err
	}
	phases.embedPost = time.Since(phaseStarted)
	ollama = embeddingRuntimeMetrics{total: embeddingMetricDuration(reply.TotalDuration), load: embeddingMetricDuration(reply.LoadDuration),
		promptEvalTokens: embeddingMetricCount(reply.PromptEvalCount), promptEval: embeddingMetricDuration(reply.PromptEvalDuration)}
	stage = "response_validation"
	dimensions, validationErr := validateEmbeddingBatch(reply, name, len(inputs))
	if validationErr != nil {
		return nil, profile, validationErr
	}
	profile.Dimensions = dimensions
	stage = "complete"
	vectors = cloneEmbeddingVectors(reply.Embeddings)
	rememberWhiffEmbeddings(ctx, inputs, vectors, cfg, profile)
	return vectors, profile, nil
}
