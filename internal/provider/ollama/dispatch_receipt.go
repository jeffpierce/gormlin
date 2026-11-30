package ollama

import (
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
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

// noteBinding names the exact route and model this attempt ran on.
func (a *Adapter) noteBinding(u *diag.Unit, req seam.DispatchRequest) {
	var observationID seam.OpaqueID
	if req.RouteModel != nil {
		observationID = req.RouteModel.ObservationID
	}
	note(u, "", "account_id", string(a.binding.AccountID), "route_instance_id", string(a.binding.RouteInstanceID),
		"route_generation", a.binding.RouteGeneration, "model", a.binding.VendorModelID,
		"model_observation_id", string(observationID), "config_revision", req.Command.ConfigRevision)
}

// noteRequest records every decision that shapes the request Ollama receives,
// with planned and observed window values kept separate. The window's full
// derivation is on the preparation event.
func noteRequest(u *diag.Unit, req seam.DispatchRequest, body []byte, plan *requestPlan) {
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
	note(u, "", "decision", decision, "cause", cause, "stream", req.Command.Stream, "body_bytes", len(body),
		"purpose", req.Purpose, "max_output_tokens", req.MaxTokens, "wire_output_cap", wireOutputCap,
		"input_modalities", imageInputFactName(req), "preparation_instruction_bytes", len(req.ContextPreparationInstructions))
	note(u, "think", "requested", think.requested, "decision", encodedOrOmitted(think.encoded), "cause", think.cause,
		"provider_default_applied", think.providerDefault, "capability_observed", think.capabilityObserved,
		"advertised_default_observed", think.defaultObserved)
	if think.encoded {
		note(u, "think", "value_type", think.valueType, "value", think.value)
	}
	if think.defaultObserved && think.defaultValueType != "" {
		note(u, "think", "advertised_default_type", think.defaultValueType, "advertised_default", think.defaultValue)
	}
	if checkpoint := req.ContextCheckpointFact; checkpoint != nil {
		note(u, "context_checkpoint", "id", checkpoint.ID,
			"conversation_matches", checkpoint.ConversationID == req.Command.ConversationID,
			"created_by_operation_id", checkpoint.CreatedByOperationID)
	}
	note(u, "", plan.tools.logAttrs()...)
	note(u, "", plan.temperature.logAttrs()...)
	note(u, "window", "num_ctx", plan.window.numCtx, "decision", plan.window.decisionSource,
		"observed_runner", plan.window.observedTokens)
	noteBudget(u, req, plan.window)
}

// noteBudget keeps the preparation window distinct from the selected num_ctx
// and any exact loaded-runner observation. above_window_basis says the
// prepared request may be longer than the window it is checked against:
// with an observed runner Ollama rejects it (truncate false) and the turn
// compacts to that window and retries once; against a plan alone the
// provider may accept or reject it.
func noteBudget(u *diag.Unit, req seam.DispatchRequest, window contextWindowPlan) {
	budget := req.ContextBudget
	basis := window.contextDecisionBasis()
	if budget == nil {
		note(u, "budget", "window", "not_budgeted", "match", "not_budgeted", "match_basis", basis)
		return
	}
	match := "no_provider_window_basis"
	if window.observedTokens > 0 {
		match = "equal_to_observed_runner"
		if budget.WindowTokens > window.observedTokens {
			match = "above_observed_runner"
		} else if budget.WindowTokens < window.observedTokens {
			match = "below_observed_runner"
		}
	} else if window.numCtx > 0 {
		match = "equal_to_plan"
		if budget.WindowTokens > window.numCtx {
			match = "above_plan"
		} else if budget.WindowTokens < window.numCtx {
			match = "below_plan"
		}
	}
	decisionTokens := window.contextTokensForDecision()
	note(u, "budget", "window", budget.WindowTokens, "window_source", budget.WindowSource,
		"usable_tokens", budget.UsableTokens, "match", match, "match_basis", basis,
		"above_window_basis", decisionTokens > 0 && budget.WindowTokens > decisionTokens)
}

func encodedOrOmitted(encoded bool) string {
	if encoded {
		return "encoded"
	}
	return "omitted"
}
