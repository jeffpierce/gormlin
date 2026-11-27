package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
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

// noteLoadFailure names the remedy when Ollama could not load the model at
// the planned num_ctx for lack of memory: the chat request carries the same
// num_ctx, so Ollama's refusal will be shown to the operator next.
func noteLoadFailure(u *diag.Unit, configured, numCtx int64, probeErr error) {
	var httpErr *HTTPError
	if numCtx <= 0 || !errors.As(probeErr, &httpErr) || httpErr.ProviderErrorCode != "model_insufficient_memory" {
		return
	}
	remedy := "unload other models or choose a smaller model"
	if configured > 0 {
		remedy = "lower this agent's Context window in Admin › Standing Agents, unload other models, or choose a smaller model"
	}
	u.Set("configured_context_window", configured)
	u.Set("remedy", remedy)
}

// loadModel sends the same resolved num_ctx and shift/truncate flags as chat,
// so the subsequent request reuses this exact runner when the load succeeds.
// It is its own HTTP attempt and writes its own event.
func (a *Adapter) loadModel(ctx context.Context, cred seam.CredentialHandle, configured, numCtx int64) (err error) {
	ctx, unit := diag.StartUnit(ctx, a.log, diag.UnitSpec{Kind: UnitKindLoadProbe})
	defer unit.End(&err)
	unit.Set("num_ctx", numCtx)
	if err = a.sendLoadProbe(ctx, cred, numCtx); err != nil {
		setCause(unit, err, seam.PhaseProvider)
		noteLoadFailure(unit, configured, numCtx, err)
		var httpErr *HTTPError
		if errors.As(err, &httpErr) {
			unit.Set("status", httpErr.Code)
			unit.SetEffect(seam.EffectObserved)
		}
		return err
	}
	unit.SetEffect(seam.EffectObserved)
	return nil
}

func (a *Adapter) sendLoadProbe(ctx context.Context, cred seam.CredentialHandle, numCtx int64) error {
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

// note records the window decision on the preparation event: what was
// planned, why, and what the loaded runner reported, kept apart.
func (p contextWindowPlan) note(u *diag.Unit) {
	note(u, "window", "decision", p.decisionSource, "cause", p.decisionCause, "source", p.source,
		"num_ctx_sent", p.numCtx > 0, "planned", p.numCtx, "configured", p.configured,
		"model_trained", p.trained, "memory_cap", p.memoryCap, "memory_cap_known", p.capKnown,
		"physical_memory_bytes", p.physicalMemory, "model_size_bytes", p.modelSize, "model_size_source", p.modelSizeSource,
		"available_kv_cache_bytes", p.kvLimitBytes, "kv_cache_bytes_at_trained_context", p.kvAtTrained,
		"kv_cache_bytes_per_token", p.kvBytesPerToken, "load_probe", p.loadProbe,
		"observed_runner", p.observedTokens, "observed_runner_at", p.observedAt,
		"observation_source", p.observationSource(), "observation_reason", p.observationReason)
	if p.memoryErr != nil {
		u.Set("window.physical_memory_error", p.memoryErr.Error())
	}
}

func (p contextWindowPlan) observationSource() seam.ContextWindowObservationSource {
	if p.observedTokens > 0 && !p.observedAt.IsZero() {
		return seam.ContextWindowObservationOllamaRunner
	}
	return seam.ContextWindowObservationNone
}
