package ollama

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/ollamatags"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const showFailureLogLimit = 16

// RetiredModelNote marks a model the daemon still lists whose show call
// answers 410 Gone: the vendor has retired it, so it is not offered as a
// choice (frontend composerModelOption.ts) and Auto leaves it out.
const RetiredModelNote = "ollama: model_retired"

// showObservations collects each model's /api/show outcome from the
// enrichment workers (onboardingkey.OllamaShowObserver).
type showObservations struct {
	mu        sync.Mutex
	failures  map[int]string
	retired   map[int]bool
	trained   map[int]int64
	modelSize map[int]uint64
	kvProfile map[int]kvCacheProfile
	localBlob map[int]bool
}

func newShowObservations(n int) *showObservations {
	return &showObservations{failures: make(map[int]string), retired: make(map[int]bool), trained: make(map[int]int64, n),
		modelSize: make(map[int]uint64, n), kvProfile: make(map[int]kvCacheProfile, n), localBlob: make(map[int]bool)}
}

// models must match the emitted provider rows by index, after route filtering.
func (o *showObservations) seedModelFacts(models []ollamatags.Model) {
	for index, model := range models {
		o.modelSize[index] = uint64(model.Size)
		if model.Details.ContextLength != nil && *model.Details.ContextLength > 0 {
			o.trained[index] = *model.Details.ContextLength
		}
	}
}

func (o *showObservations) observe(index int, raw []byte, facts *ollamatags.ShowFacts, err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var httpErr *HTTPError
	if errors.As(err, &httpErr) && httpErr.Code == http.StatusGone {
		o.retired[index] = true
		return
	}
	if err != nil || facts == nil {
		o.failures[index] = showFailureCause(err)
		return
	}
	if facts.ContextLength != nil && *facts.ContextLength > 0 {
		o.trained[index] = *facts.ContextLength
	}
	var wire struct {
		Modelfile string                     `json:"modelfile"`
		Size      int64                      `json:"size"`
		ModelInfo map[string]json.RawMessage `json:"model_info"`
	}
	if json.Unmarshal(raw, &wire) == nil {
		if wire.Size > 0 {
			o.modelSize[index] = uint64(wire.Size)
		}
		o.kvProfile[index] = parseKVCacheProfile(wire.ModelInfo)
		if localBlobSource(wire.Modelfile) {
			o.localBlob[index] = true
		}
	}
}

func showFailureCause(err error) string {
	switch {
	case err == nil:
		return "show_unavailable"
	case errors.Is(err, ollamatags.ErrInvalid):
		return "show_facts_invalid"
	case ollamalocal.Is(err):
		return ollamalocal.Cause
	}
	return boundedError(err)
}

// applyRouteFacts finishes the inventory with what only this route knows:
// models the vendor has retired (marked, one INFO line), models whose facts
// could not be read (WARN, never silent), local weights on
// the signed-in relay (advisory note), and on the local route the context
// the daemon runs each model with, which is what Gormlin budgets against.
func (a *Adapter) applyRouteFacts(models []seam.ProviderModel, observed *showObservations) {
	observed.mu.Lock()
	defer observed.mu.Unlock()
	retired := make([]string, 0, len(observed.retired))
	for index := range observed.retired {
		models[index].UnavailableReason = RetiredModelNote
		if len(retired) < showFailureLogLimit {
			retired = append(retired, models[index].ID)
		}
	}
	if len(observed.retired) > 0 {
		sort.Strings(retired)
		a.log.Info("ollama retired models not offered", "receipt", true, "route_type", a.routeType(), "endpoint_host", a.host(),
			"retired_models", len(observed.retired), "logged_models", len(retired), "model_ids", retired, "cause", "http_status_410")
	}
	logged, shared := 0, "" // shared: the one cause of every failure, or "several"
	for _, cause := range observed.failures {
		if shared != "" && shared != cause {
			cause = "several"
		}
		shared = cause
	}
	for index, cause := range observed.failures {
		if logged == showFailureLogLimit {
			break
		}
		logged++
		a.log.Warn("ollama model facts unavailable", "route_type", a.routeType(), "endpoint_host", a.host(),
			"model_id", models[index].ID, "cause", cause, "listing_capabilities", models[index].Methods,
			"consequence", "thinking values, vision and the runtime context for this model come from the listing only until Refresh models reads them")
	}
	if len(observed.failures) > 0 {
		a.log.Warn("ollama model facts unavailable summary", "route_type", a.routeType(), "failed_models", len(observed.failures), "cause", shared,
			"logged_models", logged, "listed_models", len(models))
	}
	if a.relay {
		marked := 0
		for index := range observed.localBlob {
			if models[index].UnavailableReason == "" {
				models[index].UnavailableReason = RelayLocalModelNote
				marked++
			}
		}
		if marked > 0 {
			a.log.Info("ollama relay local models noted", "endpoint_host", a.host(), "local_models", marked,
				"note", "these run on this computer; choose them under the local Ollama connection")
		}
	}
	if a.local {
		a.applyRuntimeContexts(models, observed)
	}
}

// applyRuntimeContexts publishes the next-request default from trained model
// facts and memory. A runner already loaded by another client is transient; the
// dispatch planner reads /api/ps again only after loading its exact num_ctx.
// Modelfile num_ctx never replaces the trained context for Gormlin planning.
func (a *Adapter) applyRuntimeContexts(models []seam.ProviderModel, observed *showObservations) {
	physical, memoryErr := physicalMemoryBytes()
	for index := range models {
		model := &models[index]
		trained := observed.trained[index]
		if trained <= 0 && model.InputTokenLimit != nil {
			trained = *model.InputTokenLimit
		}
		estimate := estimateContextMemoryWindow(trained, observed.modelSize[index], observed.kvProfile[index], physical, memoryErr)
		source := estimate.source
		if estimate.chosenTokens > 0 {
			value := estimate.chosenTokens
			model.InputTokenLimit = &value
		}
		a.log.Debug("ollama model runtime context", "model_id", model.ID, "source", source,
			"model_trained_context", trained, "memory_cap_context", estimate.capTokens,
			"memory_cap_known", estimate.known, "memory_cap_cause", estimate.cause,
			"physical_memory_bytes", estimate.physicalBytes, "model_size_bytes", estimate.modelSizeBytes,
			"kv_cache_bytes_per_token", estimate.kvBytesPerTokenLogValue(),
			"input_token_limit", tokenLimitValue(model.InputTokenLimit))
	}
}

func tokenLimitValue(limit *int64) any {
	if limit == nil {
		return "unset"
	}
	return *limit
}
