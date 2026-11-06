package bridge

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// poolMemberWindow applies the pool window rule to the members the chooser
// would use. member is nil when none is admissible; the scope says why.
func poolMemberWindow(ctx context.Context, deps Deps, choice seam.RouteModelIntent) (*seam.RouteModelIntent, contextbudget.Window, seam.ContextWindowScope) {
	scope := seam.ContextWindowScope{PoolID: choice.PoolID, Rule: seam.ContextWindowRuleSmallestMember}
	if deps.RoutePools == nil {
		scope.Reason = "route pools are unavailable"
		return nil, contextbudget.Window{}, scope
	}
	pool, members, err := deps.RoutePools.Members(ctx, choice)
	if err != nil {
		scope.Reason = err.Error()
		var refusal *routing.RefError
		if errors.As(err, &refusal) {
			scope.Reason = refusal.Message
		}
		return nil, contextbudget.Window{}, scope
	}
	return contextwindow.SmallestMemberWindow(pool, members)
}

// inputOnly is the reading when no window applies (no admissible pool member):
// the size alone; the scope's Reason says why there is no percentage.
func inputOnly(ctx context.Context, deps Deps, reader seam.UsageContextReader, conversationID seam.OpaqueID) seam.ContextWindowMeasurement {
	out := seam.ContextWindowMeasurement{Status: seam.ContextStatusUnavailable, Reason: "window_unknown", ConversationID: conversationID}
	if tokens, view, ok := contextwindow.LatestInputCount(ctx, reader, conversationID); ok {
		out.Status, out.MeasurementSource, out.InputTokens = seam.ContextStatusObserved, seam.ContextMeasurementRouteInventory, &tokens
		out.AttemptID, out.ObservedAt = view.Attribution.AttemptID, &view.LastObservation.ObservedAt
		return out
	}
	if estimate, err := estimateNext(ctx, deps, conversationID); err == nil {
		out.Status, out.MeasurementSource, out.InputTokens = seam.ContextStatusEstimated, seam.ContextMeasurementNextRequestEstimate, &estimate.InputTokens
	}
	return out
}

// nextRequestEstimate replaces a reading without usage by Gormlin's estimate
// of the next request against the target's window (the pool rule's window for
// a pool member). The prior reason stays, so "no request yet" is still known.
func nextRequestEstimate(ctx context.Context, deps Deps, target contextwindow.Target, prior seam.ContextWindowMeasurement,
	window *contextbudget.Window) seam.ContextWindowMeasurement {
	estimate, err := estimateNext(ctx, deps, target.ConversationID)
	if err != nil {
		prior.Reason += "; estimate_unavailable: " + err.Error()
		return prior
	}
	resolved, model := contextwindow.TargetWindow(ctx, deps.ModelDiscovery, target)
	if window != nil {
		resolved = *window
	}
	out := seam.ContextWindowMeasurement{Status: seam.ContextStatusEstimated, Reason: prior.Reason,
		MeasurementSource: seam.ContextMeasurementNextRequestEstimate, ConversationID: target.ConversationID,
		InputTokens: &estimate.InputTokens, ModelID: model}
	if resolved.Tokens > 0 {
		resolved.Apply(&out)
	}
	return out
}

func estimateNext(ctx context.Context, deps Deps, conversationID seam.OpaqueID) (seam.ContextRequestEstimate, error) {
	estimator, ok := deps.Authority.(seam.UsageContextEstimator)
	if !ok {
		return seam.ContextRequestEstimate{}, errors.New("estimator_unwired")
	}
	return estimator.EstimateNextRequest(ctx, conversationID)
}
