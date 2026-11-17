package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type nativeContextPressure struct {
	trigger     string
	reason      string
	measurement seam.ContextWindowMeasurement
	budget      contextbudget.Budget
	policy      contextbudget.Policy
	checkpoint  seam.OpaqueID
	// The raw window the budget came from (context_native_threshold.go) and
	// the threshold the native agent compacts at by itself mid-turn: the same
	// number AutoSummarize uses for the decision below.
	windowSource      string
	windowReason      string
	autoCompactTokens int64
}

func (a *Authority) nativeContextPressure(ctx context.Context, job *dispatchJob,
	req seam.DispatchRequest, manual bool) nativeContextPressure {
	out := nativeContextPressure{reason: "native_session_unavailable",
		policy: contextbudget.FromSettings(&job.op.generalSettings.ContextCompaction)}
	m := a.contextMeasurement(ctx, job.cmd.ConversationID, req.Binding, req.RouteModel)
	m = contextbudget.ApplyContextBudget(m, requestContextBudget(job, req))
	out.measurement = m
	// Every native dispatch carries the threshold, including a fresh thread
	// and a manual request: Codex applies it when it loads the thread.
	a.resolveNativeBudget(ctx, req, &out)
	if manual {
		out.trigger, out.reason = "manual", "explicit_summary_request"
		return out
	}
	if req.Continuation == nil || req.Continuation.Decision.Mode != seam.ContinuationResume ||
		req.Continuation.Decision.Session == nil {
		return out
	}
	decision := req.Continuation.Decision
	if m.Status != "observed" {
		out.reason = m.Reason
		return out
	}
	if m.MeasurementSource != seam.ContextMeasurementNativeProvider || m.AttemptID == "" ||
		m.ProviderObservationID == "" || m.ObservedAt == nil || m.ObservedAt.IsZero() ||
		m.InputTokens == nil || m.WindowTokens == nil || *m.InputTokens < 0 || *m.WindowTokens <= 0 {
		out.reason = "native_usage_evidence_unavailable"
		return out
	}
	if a.nativeContextCheckpoints != nil && decision.NativeContextCheckpointID != "" {
		checkpoint, err := a.nativeContextCheckpoints.LoadNativeContextCheckpoint(ctx,
			nativeCompactionTarget(job), decision.SourceReceipt)
		if err != nil {
			out.reason = "native_checkpoint_observation_unavailable"
			return out
		}
		if checkpoint != nil && checkpoint.ID == decision.NativeContextCheckpointID {
			out.checkpoint = checkpoint.ID
			if nativeMeasurementCovered(m, *checkpoint) {
				out.reason = "native_usage_already_compacted"
				return out
			}
		}
	}
	if m.ProviderSessionID != decision.Session.ProviderSessionID || m.ProviderTurnID == "" ||
		m.ProviderTurnID != decision.Session.ProviderTurnID {
		out.reason = "native_usage_source_turn_mismatch"
		return out
	}
	// out.budget was derived from this same measured window (resolveNativeBudget).
	if !out.policy.Valid() || !out.budget.Viable {
		out.reason = "native_context_budget_unavailable"
		return out
	}
	out.reason = "below_automatic_threshold"
	if out.policy.AutoSummarize(out.budget, *m.InputTokens) {
		out.trigger, out.reason = "auto-threshold", "native_observed_input_exceeds_threshold"
	}
	return out
}

// A late copy of the pre-compaction turn is still covered regardless of its
// arrival timestamp. A later completed turn has a different exact turn ID and
// must be evaluated again, even when its numeric input count did not change.
func nativeMeasurementCovered(m seam.ContextWindowMeasurement, checkpoint seam.NativeContextCheckpoint) bool {
	source, compacted := checkpoint.SourceSession, checkpoint.Observation.Session
	return (m.ProviderSessionID == source.ProviderSessionID && m.ProviderTurnID == source.ProviderTurnID) ||
		(m.ProviderSessionID == compacted.ProviderSessionID && m.ProviderTurnID == compacted.ProviderTurnID)
}

func (a *Authority) logNativeContextPressure(job *dispatchJob, pressure nativeContextPressure) {
	m := pressure.measurement
	var input, window, observedAt any
	if m.InputTokens != nil {
		input = *m.InputTokens
	}
	if m.WindowTokens != nil {
		window = *m.WindowTokens
	}
	if m.ObservedAt != nil {
		observedAt = m.ObservedAt.UTC().Format(time.RFC3339Nano)
	}
	logAt := a.log.Info
	effect := "none"
	if pressure.reason == "native_context_budget_unavailable" {
		// Automatic native compaction is off for this turn; say so loudly.
		logAt = a.log.Warn
		effect = "automatic native compaction is off for this turn"
	}
	midTurn := "the native agent compacts by itself before any request that would pass auto_compact_tokens"
	if pressure.autoCompactTokens <= 0 {
		logAt = a.log.Warn
		midTurn = "no threshold: the native agent compacts only at its own default, which can be above the usable budget"
	}
	logAt("message.native_context_preparation_decision", "module", "message", "receipt", true, "effect", effect,
		"auto_compact_tokens", pressure.autoCompactTokens, "auto_compact_source", "first count above usable_tokens x hard_at",
		"mid_turn_compaction", midTurn, "budget_window_source", pressure.windowSource,
		"budget_window_reason", pressure.windowReason,
		"operation_id", job.op.operationID, "trace_id", job.op.traceID,
		"config_revision", job.op.configRevision,
		"conversation_id", job.cmd.ConversationID, "trigger", pressure.trigger, "reason", pressure.reason,
		"measurement_source", m.MeasurementSource, "usage_attempt_id", m.AttemptID,
		"provider_observation_id", m.ProviderObservationID, "thread_id", m.ProviderSessionID,
		"turn_id", m.ProviderTurnID, "usage_observed_at", observedAt,
		"input_tokens", input, "model_window_tokens", window,
		"preparation_window_tokens", pressure.budget.InputWindowTokens,
		"reserve_tokens", pressure.budget.ReplyReserveTokens, "usable_tokens", pressure.budget.UsableTokens,
		"budget_source", m.BudgetSource, "budget_reason", m.BudgetReason,
		"budget_config_revision", m.BudgetConfigRevision, "budget_operation_id", m.BudgetOperationID,
		"budget_standing_agent_id", m.BudgetStandingAgentID,
		"window_source", m.WindowSource, "window_source_reason", m.WindowSourceReason, "model_id", m.ModelID,
		"window_capped", m.WindowCapped, "window_model_limit_tokens", observedCounterValue(m.WindowModelLimitTokens),
		"window_price_tier_tokens", observedCounterValue(m.WindowPriceTierTokens), "window_long_context_opt_in", m.WindowLongContextOptIn,
		"window_full_source", windowFullSource(m), "window_choice", m.WindowChoice,
		"warn_at", pressure.policy.WarnAt, "hard_at", pressure.policy.HardAt, "covered_checkpoint_id", pressure.checkpoint)
	a.warnContextWindow(job, m)
}
