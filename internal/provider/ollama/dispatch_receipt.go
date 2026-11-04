package ollama

import (
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// dispatchLog is the operation-scoped logger for every line of one dispatch,
// including refusals before anything is sent.
func (a *Adapter) dispatchLog(req seam.DispatchRequest) *slog.Logger {
	var observationID seam.OpaqueID
	if req.RouteModel != nil {
		observationID = req.RouteModel.ObservationID
	}
	return a.log.With("operation_id", req.Command.OperationID, "trace_id", req.Command.TraceID,
		"account_id", a.binding.AccountID, "route_instance_id", a.binding.RouteInstanceID,
		"route_generation", a.binding.RouteGeneration, "vendor_model_id", a.binding.VendorModelID,
		"model_observation_id", observationID, "config_revision", req.Command.ConfigRevision)
}

// dispatchAttrs is the "ollama request dispatch" receipt: every decision that
// shapes the request Ollama receives, including the context window it runs
// with and whether num_ctx was sent (route fitness gate item 4).
func dispatchAttrs(req seam.DispatchRequest, body []byte, plan *requestPlan) []any {
	think := decideOllamaThink(req.ReasoningEffort, req.RouteModel)
	decision, cause := "dispatch_provider_request", "accepted_request_setting"
	if req.Purpose == "context_compaction" {
		think.encoded, think.providerDefault, think.cause = true, false, "context_summary_thinking_disabled"
		think.valueType, think.value = "boolean", false
		decision, cause = "dispatch_context_summary", "thinking_disabled_on_wire"
		if req.ContextSummaryRetry {
			think.cause = "context_summary_retry_thinking_disabled"
			decision, cause = "retry_context_summary", "thinking_disabled_on_wire"
		}
	}
	var wire struct {
		Options map[string]json.RawMessage `json:"options"`
	}
	_ = json.Unmarshal(body, &wire)
	var wireOutputCap int
	_ = json.Unmarshal(wire.Options["num_predict"], &wireOutputCap)
	attrs := []any{"module", "provider.ollama", "receipt", true, "decision", decision, "cause", cause,
		"stream", req.Command.Stream, "body_bytes", len(body), "purpose", req.Purpose,
		"max_output_tokens", req.MaxTokens, "wire_output_cap", wireOutputCap, "truncate", false, "shift", false,
		"input_modalities", imageInputFactName(req),
		"preparation_instruction_bytes", len(req.ContextPreparationInstructions),
		"requested_effort", think.requested, "native_effort_decision", encodedOrOmitted(think.encoded),
		"native_effort_decision_cause", think.cause, "provider_default_applied", think.providerDefault,
		"thinking_capability_observed", think.capabilityObserved,
		"advertised_default_observed", think.defaultObserved}
	if checkpoint := req.ContextCheckpointFact; checkpoint != nil {
		attrs = append(attrs, "context_checkpoint_id", checkpoint.ID,
			"context_checkpoint_conversation_matches", checkpoint.ConversationID == req.Command.ConversationID,
			"context_checkpoint_created_by_operation_id", checkpoint.CreatedByOperationID)
	}
	if think.encoded {
		attrs = append(attrs, "encoded_think_value_type", think.valueType, "encoded_think_value", think.value)
	}
	if think.defaultObserved && think.defaultValueType != "" {
		attrs = append(attrs, "advertised_think_default_type", think.defaultValueType,
			"advertised_think_default_value", think.defaultValue)
	}
	attrs = append(attrs, plan.tools.logAttrs()...)
	attrs = append(attrs, plan.window.logAttrs()...)
	attrs = append(attrs, budgetAttrs(req, plan.window)...)
	return append(attrs, plan.temperature.logAttrs()...)
}

// budgetAttrs put the window context preparation budgeted this request
// against beside the window Ollama runs it with (route fitness gate item 4:
// context_window_match "equal").
func budgetAttrs(req seam.DispatchRequest, window contextWindowPlan) []any {
	budget := req.ContextBudget
	if budget == nil {
		return []any{"budgeted_context_window", "not_budgeted", "context_window_match", "not_budgeted"}
	}
	match := "equal"
	switch {
	case window.effective <= 0:
		match = "runtime_not_observed"
	case budget.WindowTokens > window.effective:
		match = "budget_above_runtime"
	case budget.WindowTokens < window.effective:
		match = "budget_below_runtime"
	}
	return []any{"budgeted_context_window", budget.WindowTokens, "budget_window_source", budget.WindowSource,
		"budget_usable_tokens", budget.UsableTokens, "context_window_match", match}
}

// warnBudgetAboveRuntime flags, at the decision point, a request budgeted
// against a larger window than the one Ollama runs: typically the first turn
// after a model switch, budgeted against the model list's limit.
func warnBudgetAboveRuntime(log *slog.Logger, req seam.DispatchRequest, window contextWindowPlan) {
	budget := req.ContextBudget
	if budget == nil || window.effective <= 0 || budget.WindowTokens <= window.effective {
		return
	}
	log.Info("ollama budget above runtime context", "receipt", true, "budgeted_context_window", budget.WindowTokens,
		"budget_window_source", budget.WindowSource, "effective_context_window", window.effective,
		"context_window_source", window.source, "num_ctx_sent", window.numCtx > 0,
		"consequence", "Ollama rejects a request longer than its window (truncate false); the turn then compacts to that window "+
			"and retries once, and later turns budget against the window this request reports")
}

func encodedOrOmitted(encoded bool) string {
	if encoded {
		return "encoded"
	}
	return "omitted"
}
