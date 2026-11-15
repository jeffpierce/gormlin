package ollama

import (
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// hostToolsFit is the rule for whether Gormlin's tool catalog travels with a
// request: its estimate (seam.EstimateToolDefinitionTokens) may take at most
// a quarter of the window. Context preparation keeps half of a small window
// as the reply reserve, so a quarter of the window is half of the usable
// budget, and the other half stays for the conversation. Gormlin's catalog is
// far larger than Ollama's 4,096-token default window: sending it there gets
// every turn rejected as too long, and compacting cannot shrink the tools.
func hostToolsFit(toolTokens, windowTokens int64) bool {
	return toolTokens <= 0 || windowTokens <= 0 || toolTokens <= windowTokens/4
}

// requiredToolWindow is the smallest window, in whole KiB of tokens, that
// hostToolsFit accepts for toolTokens.
func requiredToolWindow(toolTokens int64) int64 {
	return (toolTokens*4 + 1023) / 1024 * 1024
}

var _ seam.HostToolWindowPolicy = (*Adapter)(nil)

// HostToolsFit lets context preparation predict the same decision, so it
// never budgets (or compacts for) tools this adapter will not send.
func (a *Adapter) HostToolsFit(toolTokens, windowTokens int64) bool {
	return hostToolsFit(toolTokens, windowTokens)
}

// decideToolWindow uses the exact runner observation when available, otherwise
// the selected request plan or preparation budget. The notice preserves which
// basis triggered withholding instead of claiming an unobserved window ran.
func (a *Adapter) decideToolWindow(log *slog.Logger, req seam.DispatchRequest, plan *requestPlan) error {
	definitions, err := a.toolDefinitions(req)
	if err != nil {
		return err
	}
	tools := &plan.tools
	tools.catalogTokens = seam.EstimateToolDefinitionTokens(definitions)
	tools.windowTokens, tools.windowSource = plan.window.contextTokensForDecision(), plan.window.contextDecisionBasis()
	if tools.windowTokens <= 0 && req.ContextBudget != nil {
		tools.windowTokens, tools.windowSource = req.ContextBudget.WindowTokens, "preparation_budget"
	}
	if hostToolsFit(tools.catalogTokens, tools.windowTokens) {
		return nil
	}
	tools.withheld, tools.requiredWindow = true, requiredToolWindow(tools.catalogTokens)
	warnOnce(log, "tools_withheld|"+string(a.binding.ModelBindingID)+"|"+a.toolsRemedyCode(plan), "ollama host tools withheld", "tool_definition_count", len(definitions),
		"tool_overhead_tokens", tools.catalogTokens, "planned_context_window", plan.window.numCtx,
		"observed_runner_context_window", plan.window.observedTokens, "observation_reason", plan.window.observationReason,
		"tools_window_tokens", tools.windowTokens, "tools_window_source", tools.windowSource,
		"required_context_window", tools.requiredWindow, "num_ctx_sent", plan.window.numCtx > 0,
		"model_trained_context", plan.window.trained, "remedy", a.toolsRemedyCode(plan),
		"consequence", "the request will be sent without tools; no reply outcome is confirmed yet")
	return nil
}

func (a *Adapter) toolsRemedyCode(plan *requestPlan) string {
	switch {
	case plan.window.trained > 0 && plan.tools.requiredWindow > plan.window.trained:
		return "choose_larger_context_model"
	case plan.window.numCtx > 0 && plan.window.observedTokens > 0 && plan.window.observedTokens < plan.window.numCtx:
		return "ollama_runtime_context_mismatch"
	case a.local && plan.window.numCtx > 0:
		return "raise_agent_context_window"
	case a.local:
		return "raise_ollama_context_length"
	}
	return "choose_larger_context_model"
}

// withheldReport is the outcome fact the message authority shows as a
// conversation notice. Gormlin-authored: numbers, the model id and a remedy.
func (a *Adapter) withheldReport(plan *requestPlan) *seam.HostToolsWithheld {
	tools := plan.tools
	if !tools.withheld {
		return nil
	}
	model := a.binding.VendorModelID
	notice := fmt.Sprintf("Gormlin's tools were not sent to model '%s': Gormlin budgets about %s tokens for them, and %s, which is too small to hold them beside the conversation. This request was sent without tools.",
		model, provider.FormatTokens(tools.catalogTokens), a.toolsWindowDescription(plan))
	required := provider.FormatTokens(tools.requiredWindow)
	switch a.toolsRemedyCode(plan) {
	case "ollama_runtime_context_mismatch":
		notice += " Gormlin requested a " + provider.FormatTokens(plan.window.numCtx) +
			"-token window, but Ollama reported this request ran with " + provider.FormatTokens(plan.window.observedTokens) +
			" tokens. Check Ollama's model loading and available memory, or choose a smaller model."
	case "raise_agent_context_window":
		if plan.window.observedTokens == 0 {
			notice += " Gormlin set num_ctx to " + provider.FormatTokens(plan.window.numCtx) +
				" tokens, but the exact runner window could not be confirmed."
		}
		notice += " To give it tools, set this agent's Context window to at least " + required +
			" tokens in Admin › Standing Agents; Ollama will be asked to load the model with that window, which uses more memory."
	case "raise_ollama_context_length":
		notice += " To give it tools, raise Ollama's context length to at least " + required +
			" tokens (Ollama app › Settings › Context length, or OLLAMA_CONTEXT_LENGTH), or set a standing agent's Context window to at least " +
			required + "; a larger window uses more memory."
	default:
		if plan.window.trained > 0 {
			notice += " This model's own maximum context (" + provider.FormatTokens(plan.window.trained) +
				" tokens) is below the " + required + " tokens Gormlin needs to send them; to use tools, choose a model with a larger context window."
		} else {
			notice += " To use tools, choose a model with a context window of at least " + required + " tokens."
		}
	}
	return &seam.HostToolsWithheld{ToolTokens: tools.catalogTokens, WindowTokens: tools.windowTokens,
		RequiredWindowTokens: tools.requiredWindow, Notice: notice}
}

func (a *Adapter) toolsWindowDescription(plan *requestPlan) string {
	window := provider.FormatTokens(plan.tools.windowTokens)
	switch plan.tools.windowSource {
	case "observed_runner":
		return "Ollama reported this request's loaded runner window at " + window + " tokens"
	case "planned_request":
		return "Gormlin selected num_ctx of " + window + " tokens, but the exact runner window was not observed"
	case "preparation_budget":
		return "the Gormlin preparation budget was " + window + " tokens, but the exact runner window was not observed"
	default:
		return "the context window was unavailable to Gormlin"
	}
}
