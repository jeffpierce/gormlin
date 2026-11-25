package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The keyframe read is best-effort and bounded. It runs before the current
// request's usage attempt is admitted, so it can describe only earlier turns.
func (a *Authority) harnessKeyframe(ctx context.Context, now time.Time, history seam.Transcript,
	conversationID seam.OpaqueID, binding seam.BindingCoordinate, routeModel *seam.RouteModelCoordinate,
	tier seam.ResolvedPermissionTier, effort string, replyMaxTokens int64, policy seam.ContextCompactionSettings, configuredWindow *int64,
	budgetSnapshot ...seam.ContextBudgetSnapshot) string {
	measurement := a.contextMeasurement(ctx, conversationID, binding, routeModel)
	if len(budgetSnapshot) > 0 {
		measurement = contextbudget.ApplyContextBudget(measurement, budgetSnapshot[0])
	} else {
		// Historical test/legacy callers have no accepted operation snapshot.
		measurement.ConfiguredWindowTokens = configuredWindow
	}
	targetObservation := seam.OpaqueID("")
	if routeModel != nil {
		targetObservation = routeModel.ObservationID
	}
	a.log.Info("message: keyframe context", "module", "message", "conversation_id", conversationID,
		"status", measurement.Status, "reason", measurement.Reason,
		"attempt_id", measurement.AttemptID, "inventory_id", measurement.ObservationID,
		"request_inventory_id", measurement.RequestObservationID,
		"window_attempt_id", measurement.WindowAttemptID, "window_observed_at", measurement.WindowObservedAt,
		"input_tokens", observedCounterValue(measurement.InputTokens), "window_tokens", observedCounterValue(measurement.WindowTokens),
		"usable_tokens", observedCounterValue(measurement.UsableTokens), "usage_observed_at", measurement.ObservedAt,
		"window_source", measurement.WindowSource, "window_source_reason", measurement.WindowSourceReason,
		"window_evidence", measurement.WindowEvidence,
		"window_capped", measurement.WindowCapped, "window_model_limit_tokens", observedCounterValue(measurement.WindowModelLimitTokens),
		"window_price_tier_tokens", observedCounterValue(measurement.WindowPriceTierTokens),
		"window_long_context_opt_in", measurement.WindowLongContextOptIn,
		"window_full_source", windowFullSource(measurement), "window_choice", measurement.WindowChoice,
		"budget_source", measurement.BudgetSource, "budget_reason", measurement.BudgetReason,
		"budget_config_revision", measurement.BudgetConfigRevision, "budget_operation_id", measurement.BudgetOperationID,
		"budget_standing_agent_id", measurement.BudgetStandingAgentID,
		"target_inventory_id", targetObservation, "target_model_id", binding.VendorModelID,
		"model_id", measurement.ModelID, "permission_tier", tier.Tier, "permission_tier_source", tier.Source)
	effort = keyframeEffort(binding, routeModel, effort)
	return formatHarnessKeyframeWithPolicy(now, history, binding, tier.Tier, effort, measurement, contextbudget.FromSettings(&policy), replyMaxTokens)
}

func observedCounterValue(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}
