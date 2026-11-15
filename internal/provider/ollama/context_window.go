package ollama

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ModelContextWindowFact is the usage fact naming a context length reported by
// Ollama's exact loaded runner. A planned num_ctx is stored separately and is
// never promoted into this provider-observed fact.
const ModelContextWindowFact = "model_context_window"
const ModelPlannedContextWindowFact = "model_planned_context_window"
const ModelTrainedContextWindowFact = "model_trained_context_window"
const ModelMemoryCapWindowFact = "model_memory_cap_context_window"
const ModelMemoryCappedFact = "model_context_window_memory_capped"
const ModelMemoryCapKnownFact = "model_memory_cap_known"

// ModelOllamaDefaultWindowFact marks a request whose window Gormlin could not
// size (no trained context, or no memory for any KV cache), so num_ctx was
// left to Ollama and the meter names that instead of blocking the turn.
const ModelOllamaDefaultWindowFact = "model_context_window_ollama_default"

const ollamaDefaultWindowSource = string(seam.ContextWindowDecisionOllamaDefault)

// contextWindowPlan is how one local request's context is decided and what it
// will be. Every known local default is sent as num_ctx, so a Modelfile's
// smaller runtime default cannot replace the trained or memory-capped window.
type contextWindowPlan struct {
	numCtx            int64
	observedTokens    int64
	observedAt        time.Time
	source            string
	decisionSource    string
	observationReason seam.ContextWindowEvidenceReason
	configured        int64
	trained           int64
	memoryCap         int64
	physicalMemory    uint64
	modelSize         uint64
	modelSizeSource   string
	kvLimitBytes      uint64
	kvAtTrained       float64
	kvBytesPerToken   float64
	capKnown          bool
	memoryCapped      bool
	decisionCause     string
	loadProbe         string
}

// planContextWindow decides num_ctx and observes the loaded runner before the
// request is sent. It loads the model with exactly the chat request's
// launch attributes, then reads the runner's context: a runner another client
// launched with a different num_ctx is reloaded by that load, so the context
// read afterwards is the one this request runs with. On remote routes the
// daemon does not run the model and the window is not observed here.
func (a *Adapter) planContextWindow(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, facts dispatchFacts) contextWindowPlan {
	plan := contextWindowPlan{trained: facts.trainedContext, source: "not_observed"}
	if req.RequestSettings != nil && req.RequestSettings.ContextWindowTokens != nil && *req.RequestSettings.ContextWindowTokens > 0 {
		plan.configured = *req.RequestSettings.ContextWindowTokens
	}
	if !a.local {
		plan.decisionSource = string(seam.ContextWindowDecisionRemote)
		plan.source = plan.decisionSource
		plan.observationReason = seam.ContextWindowEvidenceRemote
		return plan
	}
	physical, memoryErr := physicalMemoryBytes()
	estimate := estimateContextMemoryWindow(plan.trained, uint64(max(facts.modelSize, 0)), facts.kvProfile, physical, memoryErr)
	plan.physicalMemory, plan.modelSize, plan.memoryCap = estimate.physicalBytes, estimate.modelSizeBytes, estimate.capTokens
	plan.modelSizeSource = facts.modelSizeSource
	if plan.modelSizeSource == "" && plan.modelSize == 0 {
		plan.modelSizeSource = "unavailable"
	}
	plan.kvLimitBytes, plan.kvAtTrained = estimate.kvLimitBytes, estimate.kvAtTrained
	plan.kvBytesPerToken, plan.capKnown = estimate.kvBytesPerTokenLogValue(), estimate.known
	baseWindow := estimate.chosenTokens
	if plan.configured == 0 && (plan.trained <= 0 || estimate.source == "memory_cap_below_minimum") {
		// Never block a turn over a missing or impossible estimate (project lead,
		// 2026-10-21: default is the trained context capped by memory, and
		// never degrade silently, not "refuse"). Leave num_ctx to Ollama, say
		// so by name, and let /api/ps report the window that actually ran.
		plan.decisionSource, plan.decisionCause = ollamaDefaultWindowSource, estimate.cause
		warnOnce(log, "left_to_ollama|"+string(a.binding.ModelBindingID)+"|"+estimate.cause, "ollama context window left to Ollama", "cause", estimate.cause,
			"model_trained_context", plan.trained, "physical_memory_bytes", estimate.physicalBytes,
			"model_size_bytes", estimate.modelSizeBytes,
			"effect", "num_ctx is not sent; Ollama's own default applies and /api/ps reports the window that ran; set a Context window in Admin to choose one")
	}
	if plan.configured > 0 && plan.trained > 0 {
		// The operator wins over the memory estimate, but Ollama cannot run
		// above the model's own trained maximum.
		baseWindow = plan.trained
	}
	if baseWindow > 0 || plan.configured > 0 {
		configured := (*int64)(nil)
		if plan.configured > 0 {
			configured = &plan.configured
		}
		resolved := contextbudget.ResolveWindow(contextbudget.WindowInput{RouteTypeID: string(a.binding.RouteTypeID),
			VendorModelID: a.binding.VendorModelID, Provider: baseWindow,
			ProviderSource: seam.ContextWindowSourceRouteInventory, Configured: configured})
		plan.numCtx = resolved.Tokens
		switch {
		case resolved.Source == seam.ContextWindowSourceConfigured:
			plan.decisionSource, plan.decisionCause = string(seam.ContextWindowDecisionOperatorConfigured), "explicit_operator_window"
		case estimate.source == "memory_capped_context" || estimate.source == "memory_cap_below_minimum":
			if estimate.source == "memory_cap_below_minimum" {
				plan.decisionSource = string(seam.ContextWindowDecisionMemoryBelowMinimum)
			} else {
				plan.decisionSource = string(seam.ContextWindowDecisionMemoryCapped)
			}
			plan.decisionCause, plan.memoryCapped = estimate.cause, true
		case estimate.known:
			plan.decisionSource, plan.decisionCause = string(seam.ContextWindowDecisionTrained), estimate.cause
		default:
			plan.decisionSource, plan.decisionCause = string(seam.ContextWindowDecisionTrainedCapUnreported), estimate.cause
		}
		if plan.configured > 0 && plan.trained > 0 && plan.configured > plan.trained {
			plan.decisionSource, plan.decisionCause = string(seam.ContextWindowDecisionTrainedOperatorCeiling), "configured_window_exceeds_model_trained_context"
			plan.memoryCapped = false
			warnOnce(log, "configured_above_max|"+string(a.binding.ModelBindingID)+"|"+strconv.FormatInt(plan.configured, 10), "ollama configured context window above model maximum", "configured_context_window", plan.configured,
				"model_trained_context", plan.trained, "num_ctx", plan.numCtx,
				"consequence", "num_ctx is capped at the model's maximum and Gormlin budgets against that window")
		}
	} else if plan.decisionSource == "" {
		plan.decisionSource, plan.decisionCause = string(seam.ContextWindowDecisionTrainedUnavailable), estimate.cause
	}
	plan.source = plan.decisionSource
	log.Info("ollama context window resolved", plan.receiptAttrs()...)
	if probeErr := a.loadModel(ctx, req.Credential, plan.numCtx); probeErr != nil {
		plan.loadProbe = "failed:" + boundedError(probeErr)
		warnContextWindowLoad(log, plan, probeErr)
	} else if loaded, found, err := a.loadedContext(ctx, req.Credential); err != nil {
		plan.loadProbe = "ps_unavailable:" + boundedError(err)
	} else if !found {
		plan.loadProbe = "loaded_context_unreported"
	} else {
		plan.observedTokens, plan.observedAt, plan.source, plan.loadProbe = loaded, time.Now().UTC(), "loaded_runner", "loaded"
		plan.observationReason = seam.ContextWindowEvidenceNone
		if loaded != plan.numCtx && plan.numCtx > 0 {
			plan.memoryCapped = false
			warnOnce(log, "loaded_differs|"+string(a.binding.ModelBindingID)+"|"+strconv.FormatInt(loaded, 10), "ollama loaded context differs from requested window", "requested_num_ctx", plan.numCtx,
				"loaded_runner_context", loaded, "cause", "api_ps_reported_different_context",
				"consequence", "the reported runtime window is used for this request and the context meter")
		}
		return plan
	}
	if strings.HasPrefix(plan.loadProbe, "failed:") {
		plan.observationReason = seam.ContextWindowEvidenceLoadFailed
	} else if strings.HasPrefix(plan.loadProbe, "ps_unavailable:") {
		plan.observationReason = seam.ContextWindowEvidenceRunnerReadFailed
	} else {
		plan.observationReason = seam.ContextWindowEvidenceRunnerNotReported
	}
	if plan.numCtx > 0 {
		plan.source = plan.decisionSource + "_unconfirmed"
	} else {
		// Modelfile num_ctx is intentionally not a planning fallback. Without
		// trained facts, only an exact /api/ps observation can name the window.
		plan.source = string(seam.ContextWindowDecisionTrainedUnavailable)
	}
	if ctx.Err() == nil {
		consequence := "the selected num_ctx is retained as a plan; the meter keeps the runner window unobserved"
		if plan.numCtx <= 0 {
			consequence = "this request's window is unknown; the meter keeps the model list's limit until a request reports one"
		}
		warnOnce(log, "not_observed|"+string(a.binding.ModelBindingID)+"|"+plan.loadProbe, "ollama runtime context not observed", "load_probe", plan.loadProbe,
			"model_trained_context", plan.trained, "planned_context_window", plan.numCtx, "planned_source", plan.decisionSource,
			"observation_reason", plan.observationReason,
			"modelfile_num_ctx_ignored", facts.parameters.RuntimeContext(plan.trained),
			"consequence", consequence)
	}
	return plan
}

func (p contextWindowPlan) contextTokensForDecision() int64 {
	if p.observedTokens > 0 {
		return p.observedTokens
	}
	return p.numCtx
}

func (p contextWindowPlan) contextDecisionBasis() string {
	if p.observedTokens > 0 {
		return "observed_runner"
	}
	if p.numCtx > 0 {
		return "planned_request"
	}
	return "unknown"
}

func (p contextWindowPlan) evidence() *seam.ContextWindowEvidence {
	evidence := &seam.ContextWindowEvidence{
		DecisionSource:    seam.ContextWindowDecisionSource(p.decisionSource),
		ObservationReason: p.observationReason,
	}
	if p.numCtx > 0 {
		planned := p.numCtx
		evidence.PlannedTokens = &planned
	}
	if p.observedTokens > 0 && !p.observedAt.IsZero() {
		observed, observedAt := p.observedTokens, p.observedAt
		evidence.ObservedTokens = &observed
		evidence.ObservationSource = seam.ContextWindowObservationOllamaRunner
		evidence.ObservedAt = &observedAt
		evidence.ObservationReason = seam.ContextWindowEvidenceNone
	}
	return evidence
}
