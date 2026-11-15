package bridge

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// contextWindow is the Chat meter's reading for the selected conversation and
// choice. The size is a retained provider count or a qualified local estimate;
// active, native-owned or changing state can leave it explicitly unavailable. The window
// comes from one rule: a single model's own window, or for a pool or Auto the
// tightest usable capacity among its admissible members (WindowScope names it).
func contextWindow(ctx context.Context, deps Deps, req seam.UsageSummaryRequest, live seam.UsageLiveProjection) seam.ContextWindowMeasurement {
	if req.SelectedRouteModel == nil && req.SelectedBindingID != "" &&
		(live.SelectedBinding == nil || live.SelectedBinding.ModelBindingID != req.SelectedBindingID) {
		return contextwindow.Unavailable(req.ContextConversationID, "selected_binding_mismatch")
	}
	reader, _ := deps.Usage.(seam.UsageContextReader)
	target := contextwindow.Target{
		ConversationID: req.ContextConversationID,
		Binding:        live.SelectedBinding,
		RouteModel:     req.SelectedRouteModel,
	}
	if target.RouteModel != nil {
		target.Binding = nil // the explicit route selection owns the mode/target
	}
	if target.ConversationID == "" {
		return contextwindow.Unavailable(target.ConversationID, "conversation_not_selected")
	}
	var scope *seam.ContextWindowScope
	var poolDenominator *seam.ContextWindowMeasurement
	var poolCapture *poolBudgetCapture
	if target.RouteModel != nil && target.RouteModel.IsPool() {
		member, denominator, resolved, capture := poolMemberWindow(ctx, deps, reader, target.ConversationID, *target.RouteModel)
		scope = &resolved
		if member == nil {
			return withScope(inputOnly(ctx, deps, reader, target.ConversationID), scope)
		}
		target.RouteModel, poolDenominator, poolCapture = member, &denominator, capture
	}
	// Only a pool member the host could not qualify is skipped; the operator's own
	// choice is always measured, and Measure names any real model difference.
	measurement := contextwindow.Unavailable(target.ConversationID, "pool_member_not_listed")
	if poolDenominator == nil || target.RouteModel.Complete() {
		measurement = contextwindow.Measure(ctx, reader, deps.ModelDiscovery, target)
	}
	if !measurement.HasUsage() {
		measurement = nextRequestEstimate(ctx, deps, target, measurement, nil)
	}
	if poolDenominator != nil {
		if !poolCapture.unchanged(ctx, target.ConversationID) {
			if deps.Log != nil {
				deps.Log.Debug("context.pool.changed", "module", "bridge", "conversation_id", target.ConversationID,
					"pool_id", scope.PoolID, "effect", "denominator_unavailable")
			}
			scope.ModelID, scope.WindowTokens, scope.UsableTokens = "", 0, 0
			scope.Reason = "pool budget changed during reading"
			return withScope(inputOnly(ctx, deps, reader, target.ConversationID), scope)
		}
		return withScope(contextwindow.ApplyPoolDenominator(measurement, *poolDenominator), scope)
	}
	return withScope(applyBudget(ctx, deps, target, measurement), scope)
}

func withScope(m seam.ContextWindowMeasurement, scope *seam.ContextWindowScope) seam.ContextWindowMeasurement {
	m.WindowScope = scope
	return m
}

func applyBudget(ctx context.Context, deps Deps, target contextwindow.Target, measurement seam.ContextWindowMeasurement) seam.ContextWindowMeasurement {
	budgetReader, wired := deps.Authority.(seam.UsageContextBudgetReader)
	if !wired {
		measurement.BudgetSource = seam.ContextBudgetHistorical
		measurement.BudgetReason = "budget_reader_unavailable"
		return measurement
	}
	snapshot, err := budgetReader.ReadContextBudget(ctx, target)
	if err != nil {
		snapshot = seam.ContextBudgetSnapshot{Source: seam.ContextBudgetUnavailable}
		measurement = contextbudget.ApplyContextBudget(measurement, snapshot)
		measurement.BudgetReason = message.ContextBudgetFailureReason(err)
		return measurement
	}
	return contextbudget.ApplyContextBudget(measurement, snapshot)
}
