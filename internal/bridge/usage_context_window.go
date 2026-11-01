package bridge

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
	measurement := contextwindow.Measure(ctx, reader, deps.ModelDiscovery, target)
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
