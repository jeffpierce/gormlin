package contextwindow

import (
	"encoding/json"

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
	// ollamaDefault: Gormlin could not size the window and left num_ctx to
	// Ollama; the reported window is whatever the daemon ran.
	ollamaDefault bool
}

func requestWindowFacts(o *seam.UsageObservation) requestWindowEvidence {
	if o == nil || len(o.RawFacts) == 0 {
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
	if json.Unmarshal(o.RawFacts, &facts) != nil {
		return requestWindowEvidence{}
	}
	evidence := requestWindowEvidence{}
	if facts.ModelContextWindow != nil && *facts.ModelContextWindow > 0 {
		evidence.window = *facts.ModelContextWindow
	}
	if facts.ModelTrainedContextWindow != nil && *facts.ModelTrainedContextWindow > 0 {
		evidence.trained = *facts.ModelTrainedContextWindow
	}
	if facts.ModelMemoryCapWindow != nil && *facts.ModelMemoryCapWindow >= 0 {
		evidence.memoryCap = *facts.ModelMemoryCapWindow
	}
	evidence.memoryCapped = facts.ModelMemoryCapped != nil && *facts.ModelMemoryCapped == 1
	evidence.capUnreported = facts.ModelMemoryCapKnown != nil && *facts.ModelMemoryCapKnown == 0
	evidence.ollamaDefault = facts.ModelOllamaDefault != nil && *facts.ModelOllamaDefault == 1
	return evidence
}

func applyRequestWindowDecision(window contextbudget.Window, o *seam.UsageObservation) contextbudget.Window {
	return applyRequestWindowEvidence(window, requestWindowFacts(o))
}

func applyRequestWindowEvidence(window contextbudget.Window, evidence requestWindowEvidence) contextbudget.Window {
	if evidence.memoryCapped && evidence.window == window.Tokens && evidence.trained > window.Tokens {
		window.Reason = ollamaMemoryCapReason
		window.ModelLimit = evidence.trained
	} else if evidence.capUnreported && evidence.window == window.Tokens && evidence.trained > 0 {
		window.Reason = "ollama_kv_cache_cap_unreported"
		window.ModelLimit = evidence.trained
	} else if evidence.ollamaDefault && evidence.window == window.Tokens {
		window.Reason = "ollama_default_window"
		if evidence.trained > 0 {
			window.ModelLimit = evidence.trained
		}
	}
	return window
}

func latestReportedWindowEvidence(target Target, latest *seam.UsageAttemptView, recent []seam.UsageAttemptView) requestWindowEvidence {
	if target.RouteModel == nil {
		return requestWindowEvidence{}
	}
	views := make([]*seam.UsageAttemptView, 0, len(recent)+1)
	views = append(views, latest)
	for i := range recent {
		views = append(views, &recent[i])
	}
	for _, view := range views {
		if view == nil || view.Attribution.ConversationID != target.ConversationID {
			continue
		}
		selected := view.Attribution.SelectedRouteModel
		if selected == nil || !seam.SameRouteModelSelection(selected.RouteModelIntent, *target.RouteModel) {
			continue
		}
		if evidence := requestWindowFacts(view.LastObservation); evidence.window > 0 {
			return evidence
		}
	}
	return requestWindowEvidence{}
}
