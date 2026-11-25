package message

import (
	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) logPreparedKeyframeMeasurement(job *dispatchJob, m seam.ContextWindowMeasurement, budget contextbudget.Budget) {
	a.log.Info("message.context_keyframe_prepared", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "trace_id", job.op.traceID,
		"conversation_id", job.cmd.ConversationID, "config_revision", job.op.configRevision,
		"measurement_source", m.MeasurementSource, "usage_attempt_id", m.AttemptID,
		"usage_observed_at", m.ObservedAt, "input_tokens", observedCounterValue(m.InputTokens),
		"window_tokens", budget.InputWindowTokens, "usable_tokens", budget.UsableTokens,
		"measured_window_tokens", observedCounterValue(m.WindowTokens),
		"measured_usable_tokens", observedCounterValue(m.UsableTokens),
		"window_source", m.WindowSource, "window_source_reason", m.WindowSourceReason,
		"window_evidence", m.WindowEvidence,
		"window_source_vendor", m.WindowSourceVendor, "window_source_derived", m.WindowSourceDerived,
		"window_capped", m.WindowCapped, "window_model_limit_tokens", observedCounterValue(m.WindowModelLimitTokens),
		"window_price_tier_tokens", observedCounterValue(m.WindowPriceTierTokens), "window_long_context_opt_in", m.WindowLongContextOptIn,
		"model_id", m.ModelID, "status", m.Status, "reason", m.Reason, "budget_source", m.BudgetSource,
		"budget_reason", m.BudgetReason, "budget_config_revision", m.BudgetConfigRevision,
		"budget_operation_id", m.BudgetOperationID, "budget_standing_agent_id", m.BudgetStandingAgentID)
	a.warnContextWindow(job, m)
}

// Automatic context management uses the same occupancy and the same resolved
// usable budget as the human meter and harness keyframe. A labelled estimate
// also qualifies: a model switch or a request without complete usage, and
// Gormlin's local estimate when the provider has reported nothing usable. The
// first request on a smaller model must not be the one that overflows.
func (a *Authority) observedContextSummaryRequired(job *dispatchJob,
	checkpoint *seam.ContextCheckpoint, policy contextbudget.Policy,
	budget contextbudget.Budget, m seam.ContextWindowMeasurement) bool {
	reason := m.Reason
	required := false
	var input any
	decision := measuredBudget(m, budget)
	if (m.Status == "observed" || m.Status == "estimated") && m.InputTokens != nil && m.WindowTokens != nil {
		input = *m.InputTokens
		prefix := m.Status
		if m.MeasurementSource == seam.ContextMeasurementLocalEstimate {
			// Estimated from the prepared request itself (no ObservedAt), so it
			// already reflects any checkpoint.
			prefix = "local_estimate"
		}
		if checkpoint != nil && a.checkpointOrder(job, m, checkpoint, "automatic_summary_decision").Predates {
			// A checkpoint changes the prompt view. Wait for its actual following
			// request rather than repeatedly compacting a pre-checkpoint reading.
			// Ordered by sequence: a clock step back cannot make the old count
			// look newer and pay for a second compaction.
			reason = ReasonObservationPredatesCheckpoint
		} else {
			required = policy.AutoSummarize(decision, *m.InputTokens)
			reason = prefix + "_input_below_threshold"
			if required {
				reason = prefix + "_input_exceeds_threshold"
			}
		}
	}
	a.log.Info("message.context_preparation_decision", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "trace_id", job.op.traceID,
		"conversation_id", job.cmd.ConversationID, "config_revision", job.op.configRevision,
		"measurement_source", m.MeasurementSource, "usage_attempt_id", m.AttemptID,
		"usage_observed_at", m.ObservedAt, "input_tokens", input, "status", m.Status,
		"measurement_reason", m.Reason,
		"window_tokens", decision.InputWindowTokens, "usable_tokens", decision.UsableTokens,
		"preparation_usable_tokens", budget.UsableTokens, "hard_at", policy.HardAt,
		"window_source", m.WindowSource, "window_source_reason", m.WindowSourceReason,
		"window_evidence", m.WindowEvidence,
		"window_source_vendor", m.WindowSourceVendor, "window_source_derived", m.WindowSourceDerived,
		"window_capped", m.WindowCapped, "window_model_limit_tokens", observedCounterValue(m.WindowModelLimitTokens),
		"window_price_tier_tokens", observedCounterValue(m.WindowPriceTierTokens), "window_long_context_opt_in", m.WindowLongContextOptIn,
		"window_full_source", windowFullSource(m), "window_choice", m.WindowChoice,
		"model_id", m.ModelID, "automatic_summary", required, "reason", reason,
		"budget_source", m.BudgetSource, "budget_reason", m.BudgetReason,
		"budget_config_revision", m.BudgetConfigRevision, "budget_operation_id", m.BudgetOperationID,
		"budget_standing_agent_id", m.BudgetStandingAgentID)
	a.warnContextWindow(job, m)
	return required
}

// measuredBudget is the usable budget the meter shows for m: the same resolved
// window under the same accepted settings. Without one (only an invalid
// policy now), the caller's preparation budget stands; resolveContextPreparation
// derives that from this same measured window.
func measuredBudget(m seam.ContextWindowMeasurement, preparation contextbudget.Budget) contextbudget.Budget {
	if m.WindowTokens == nil || m.UsableTokens == nil || *m.UsableTokens <= 0 {
		return preparation
	}
	out := contextbudget.Budget{InputWindowTokens: contextbudget.LimitWindow(*m.WindowTokens, m.ConfiguredWindowTokens),
		UsableTokens: *m.UsableTokens, Viable: true}
	if m.ReserveTokens != nil {
		out.ReplyReserveTokens = *m.ReserveTokens
	}
	return out
}
