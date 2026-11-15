package contextwindow

import (
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const ollamaMemoryCapReason = "ollama_kv_cache_memory_cap"

type requestWindowEvidence struct {
	window        int64
	trained       int64
	memoryCap     int64
	memoryCapped  bool
	capUnreported bool
	ollamaDefault bool
	source        string
	typed         *seam.ContextWindowEvidence
	attemptID     seam.OpaqueID
	observed      *time.Time
}

// Raw legacy values never prove an Ollama runner observation. Typed evidence
// is qualified independently of the input counter and its completeness.
func requestWindowFacts(o *seam.UsageObservation) requestWindowEvidence {
	if o == nil {
		return requestWindowEvidence{}
	}
	var facts struct {
		ModelContextWindow        *int64 `json:"model_context_window"`
		ModelTrainedContextWindow *int64 `json:"model_trained_context_window"`
		ModelMemoryCapWindow      *int64 `json:"model_memory_cap_context_window"`
		ModelMemoryCapped         *int64 `json:"model_context_window_memory_capped"`
		ModelMemoryCapKnown       *int64 `json:"model_memory_cap_known"`
		ModelOllamaDefault        *int64 `json:"model_context_window_ollama_default"`
	}
	_ = json.Unmarshal(o.RawFacts, &facts)
	e := requestWindowEvidence{}
	if facts.ModelTrainedContextWindow != nil && *facts.ModelTrainedContextWindow > 0 {
		e.trained = *facts.ModelTrainedContextWindow
	}
	if facts.ModelMemoryCapWindow != nil && *facts.ModelMemoryCapWindow >= 0 {
		e.memoryCap = *facts.ModelMemoryCapWindow
	}
	e.memoryCapped = facts.ModelMemoryCapped != nil && *facts.ModelMemoryCapped == 1
	e.capUnreported = facts.ModelMemoryCapKnown != nil && *facts.ModelMemoryCapKnown == 0
	e.ollamaDefault = facts.ModelOllamaDefault != nil && *facts.ModelOllamaDefault == 1
	e.typed = qualifiedRequestWindow(o)
	if e.typed == nil && o.Source != "codex.app-server.thread/tokenUsage/updated" && facts.ModelContextWindow != nil && *facts.ModelContextWindow > 0 {
		n := *facts.ModelContextWindow
		e.typed = &seam.ContextWindowEvidence{PlannedTokens: &n, DecisionSource: seam.ContextWindowDecisionLegacyUnconfirmed,
			ObservationReason: seam.ContextWindowEvidenceLegacyUnconfirmed}
	}
	if e.typed != nil {
		if e.typed.ObservedTokens != nil {
			e.window, e.source, e.observed = *e.typed.ObservedTokens, seam.ContextWindowSourceNativeProvider, e.typed.ObservedAt
		} else if e.typed.PlannedTokens != nil {
			e.window, e.source = *e.typed.PlannedTokens, seam.ContextWindowSourcePlannedRequest
		}
	}
	return e
}

func applyRequestWindowEvidence(window contextbudget.Window, e requestWindowEvidence) contextbudget.Window {
	if e.trained > 0 {
		window.ModelLimit = e.trained
	}
	if e.memoryCapped && e.trained > window.Tokens {
		window.Reason = ollamaMemoryCapReason
	} else if e.capUnreported && e.trained > 0 {
		window.Reason = "ollama_kv_cache_cap_unreported"
	} else if e.ollamaDefault {
		window.Reason = "ollama_default_window"
	}
	return window
}

func latestReportedWindowEvidence(target Target, latest *seam.UsageAttemptView, recent []seam.UsageAttemptView) requestWindowEvidence {
	views := make([]*seam.UsageAttemptView, 0, len(recent)+1)
	views = append(views, latest)
	for i := range recent {
		views = append(views, &recent[i])
	}
	for _, view := range views {
		if view == nil || !requestWindowTargetMatches(target, view.Attribution) {
			continue
		}
		e := requestWindowFacts(view.LastObservation)
		if e.window > 0 {
			e.attemptID = view.Attribution.AttemptID
			return e
		}
	}
	return requestWindowEvidence{}
}

func requestWindowTargetMatches(target Target, a seam.UsageAttribution) bool {
	if a.ConversationID != target.ConversationID {
		return false
	}
	if target.RouteModel != nil {
		return a.SelectedRouteModel != nil && a.SelectedBinding.ModelBindingID == "" &&
			sameRequestModel(a.SelectedRouteModel.RouteModelIntent, *target.RouteModel)
	}
	return target.Binding != nil && a.SelectedRouteModel == nil && a.SelectedBinding == *target.Binding
}
