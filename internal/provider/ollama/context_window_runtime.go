package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadedContext reads the running model's context from /api/ps. found is
// false when ps answered and the model is not loaded.
func (a *Adapter) loadedContext(ctx context.Context, cred seam.CredentialHandle) (int64, bool, error) {
	running, err := a.runningContexts(ctx, cred)
	if err != nil {
		return 0, false, err
	}
	value, found := running[withDefaultTag(a.binding.VendorModelID)]
	return value, found, nil
}

// runningContexts maps each loaded model (default tag applied) to the
// context its runner was launched with, from /api/ps.
func (a *Adapter) runningContexts(ctx context.Context, cred seam.CredentialHandle) (map[string]int64, error) {
	var running struct {
		Models []struct {
			Name          string `json:"name"`
			Model         string `json:"model"`
			ContextLength int64  `json:"context_length"`
		} `json:"models"`
	}
	if _, err := a.metadata(ctx, http.MethodGet, "/api/ps", nil, cred, &running); err != nil {
		return nil, err
	}
	out := make(map[string]int64, 2*len(running.Models))
	for _, model := range running.Models {
		if model.ContextLength <= 0 {
			continue
		}
		for _, name := range []string{model.Name, model.Model} {
			if name != "" {
				out[withDefaultTag(name)] = model.ContextLength
			}
		}
	}
	return out, nil
}

func warnContextWindowLoad(log *slog.Logger, plan contextWindowPlan, probeErr error) {
	var httpErr *HTTPError
	if plan.numCtx <= 0 || !errors.As(probeErr, &httpErr) || httpErr.ProviderErrorCode != "model_insufficient_memory" {
		return
	}
	remedy := "unload other models or choose a smaller model"
	if plan.configured > 0 {
		remedy = "lower this agent's Context window in Admin › Standing Agents, unload other models, or choose a smaller model"
	}
	log.Warn("ollama context window failed to load", "configured_context_window", plan.configured,
		"num_ctx", plan.numCtx, "context_window_source", plan.decisionSource,
		"model_trained_context", plan.trained, "cause", boundedError(probeErr), "remedy", remedy,
		"consequence", "the chat request carries the same num_ctx and Ollama's refusal will be shown to the operator")
}

// loadModel sends the same resolved num_ctx and shift/truncate flags as chat,
// so the subsequent request reuses this exact runner when the load succeeds.
func (a *Adapter) loadModel(ctx context.Context, cred seam.CredentialHandle, numCtx int64) error {
	request := map[string]any{"model": a.binding.VendorModelID, "messages": []any{},
		"stream": false, "shift": false, "truncate": false}
	if numCtx > 0 {
		request["options"] = map[string]any{"num_ctx": numCtx}
	}
	body, _ := json.Marshal(request)
	loadCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	r, err := a.request(loadCtx, http.MethodPost, "/api/chat", body, cred)
	if err != nil {
		return err
	}
	resp, err := a.client.Do(r)
	if err != nil {
		if loadCtx.Err() != nil {
			return loadCtx.Err()
		}
		return transportFail("load_probe_transport_failed", dialFailureKind(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return chatHTTPError(resp.StatusCode, resp.Body, a.binding.VendorModelID)
	}
	var reply struct {
		DoneReason string `json:"done_reason"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, metadataLimit)).Decode(&reply) != nil || reply.DoneReason != "load" {
		return fail("load_probe_unexpected_reply")
	}
	return nil
}

func withContextWindow(facts map[string]int64, window contextWindowPlan) map[string]int64 {
	if facts == nil {
		facts = map[string]int64{}
	}
	if window.observedTokens > 0 {
		facts[ModelContextWindowFact] = window.observedTokens
	}
	if window.numCtx > 0 {
		facts[ModelPlannedContextWindowFact] = window.numCtx
	}
	if window.trained > 0 {
		facts[ModelTrainedContextWindowFact] = window.trained
	}
	if window.memoryCap > 0 || window.capKnown {
		facts[ModelMemoryCapWindowFact] = window.memoryCap
	}
	if window.memoryCapped {
		facts[ModelMemoryCappedFact] = 1
	}
	if window.decisionSource == ollamaDefaultWindowSource {
		facts[ModelOllamaDefaultWindowFact] = 1
	}
	if window.decisionSource == string(seam.ContextWindowDecisionTrainedCapUnreported) {
		facts[ModelMemoryCapKnownFact] = 0
	} else if window.capKnown {
		facts[ModelMemoryCapKnownFact] = 1
	}
	return facts
}

func withDefaultTag(name string) string {
	if name != "" && !strings.Contains(name, ":") {
		return name + ":latest"
	}
	return name
}

func (p contextWindowPlan) logAttrs() []any {
	return []any{"num_ctx_sent", p.numCtx > 0, "num_ctx", p.numCtx, "planned_context_window", p.numCtx,
		"observed_runner_context_window", p.observedTokens, "observed_runner_context_at", p.observedAt,
		"context_window_source", p.source, "context_window_decision_source", p.decisionSource,
		"context_window_observation_source", p.observationSource(), "context_window_observation_reason", p.observationReason,
		"configured_context_window", p.configured, "model_trained_context", p.trained,
		"memory_cap_context", p.memoryCap, "memory_cap_known", p.capKnown,
		"physical_memory_bytes", p.physicalMemory, "model_size_bytes", p.modelSize, "model_size_source", p.modelSizeSource,
		"available_kv_cache_bytes", p.kvLimitBytes, "kv_cache_bytes_at_trained_context", p.kvAtTrained,
		"kv_cache_bytes_per_token", p.kvBytesPerToken,
		"memory_cap_cause", p.decisionCause, "load_probe", p.loadProbe}
}

func (p contextWindowPlan) receiptAttrs() []any {
	return []any{"decision", p.decisionSource, "cause", p.decisionCause,
		"model_trained_context", p.trained, "memory_cap_context", p.memoryCap,
		"planned_context_window", p.numCtx, "observed_runner_context_window", p.observedTokens,
		"observed_runner_context_at", p.observedAt, "observation_source", p.observationSource(),
		"observation_reason", p.observationReason, "configured_context_window", p.configured,
		"physical_memory_bytes", p.physicalMemory, "model_size_bytes", p.modelSize, "model_size_source", p.modelSizeSource,
		"available_kv_cache_bytes", p.kvLimitBytes, "kv_cache_bytes_at_trained_context", p.kvAtTrained,
		"kv_cache_bytes_per_token", p.kvBytesPerToken,
		"memory_cap_known", p.capKnown, "source", p.decisionSource,
		"modelfile_num_ctx_ignored", "not_used_for_window_resolution"}
}

func (p contextWindowPlan) observationSource() seam.ContextWindowObservationSource {
	if p.observedTokens > 0 && !p.observedAt.IsZero() {
		return seam.ContextWindowObservationOllamaRunner
	}
	return seam.ContextWindowObservationNone
}
