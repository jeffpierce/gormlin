package bridge

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextwindow"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// poolMemberWindow applies the pool window rule to the members the chooser
// would use. member is nil when none is admissible; the scope says why.
type poolBudgetCapture struct {
	reader           seam.UsageContextPoolBudgetReader
	routes           []seam.RouteModelIntent
	read             seam.ContextPoolBudgetRead
	validateEvidence func(context.Context) bool
}

func (c *poolBudgetCapture) unchanged(ctx context.Context, id seam.OpaqueID) bool {
	if !c.validateEvidence(ctx) {
		return false
	}
	current, err := c.reader.ReadContextPoolBudgets(ctx, id, c.routes)
	return err == nil && reflect.DeepEqual(current, c.read)
}

func poolMemberWindow(ctx context.Context, deps Deps, reader seam.UsageContextReader, id seam.OpaqueID, choice seam.RouteModelIntent) (*seam.RouteModelIntent, seam.ContextWindowMeasurement, seam.ContextWindowScope, *poolBudgetCapture) {
	started := time.Now()
	scope := seam.ContextWindowScope{PoolID: choice.PoolID, Rule: seam.ContextWindowRuleTightestUsable}
	if deps.RoutePools == nil {
		scope.Reason = "route pools are unavailable"
		return nil, seam.ContextWindowMeasurement{}, scope, nil
	}
	pool, members, err := deps.RoutePools.Members(ctx, choice)
	if err != nil {
		scope.Reason = err.Error()
		var refusal *routing.RefError
		if errors.As(err, &refusal) {
			scope.Reason = refusal.Message
		}
		return nil, seam.ContextWindowMeasurement{}, scope, nil
	}
	scope.PoolID, scope.PoolName, scope.Members = pool.ID, pool.Name, len(members)
	var routes []seam.RouteModelIntent
	var eligible []routing.MemberRoute
	var causes []string
	for _, member := range members {
		if member.Cause != "" {
			causes = append(causes, member.Route.VendorModelID+": "+member.Cause)
			continue
		}
		scope.Admissible++
		routes, eligible = append(routes, member.Route), append(eligible, member)
	}
	if len(routes) == 0 {
		scope.Reason = "no admissible member"
		if len(causes) > 0 {
			scope.Reason += " (" + strings.Join(causes, "; ") + ")"
		}
		return nil, seam.ContextWindowMeasurement{}, scope, nil
	}
	budgets, ok := deps.Authority.(seam.UsageContextPoolBudgetReader)
	if !ok {
		scope.Reason = "pool budget reader unavailable"
		return nil, seam.ContextWindowMeasurement{}, scope, nil
	}
	read, err := budgets.ReadContextPoolBudgets(ctx, id, routes)
	if err != nil || len(read.Snapshots) != len(routes) {
		scope.Reason = "pool budget settings unavailable"
		if err != nil {
			scope.Reason = message.ContextBudgetFailureReason(err)
		}
		return nil, seam.ContextWindowMeasurement{}, scope, nil
	}
	views, err := contextwindow.PoolWindowEvidence(ctx, reader, id)
	if err != nil {
		scope.Reason = "pool request window evidence unavailable"
		return nil, seam.ContextWindowMeasurement{}, scope, nil
	}
	var best *seam.RouteModelIntent
	var denominator seam.ContextWindowMeasurement
	for i := range eligible {
		candidate := contextwindow.PoolCandidate(id, eligible[i], read.Snapshots[i], views)
		if candidate.UsableTokens == nil || *candidate.UsableTokens <= 0 || candidate.WindowTokens == nil || *candidate.WindowTokens <= 0 {
			scope.Reason = "pool member usable budget unavailable: " + candidate.BudgetReason
			return nil, seam.ContextWindowMeasurement{}, scope, nil
		}
		if best == nil || *candidate.UsableTokens < *denominator.UsableTokens {
			route := eligible[i].Route
			best, denominator = &route, candidate
		}
		if deps.Log != nil {
			deps.Log.Debug("context.pool.member", "module", "bridge", "conversation_id", id, "pool_id", pool.ID,
				"account_id", eligible[i].Route.AccountID, "route_id", eligible[i].Route.RouteInstanceID,
				"route_generation", eligible[i].Route.RouteGeneration, "model_id", eligible[i].Route.VendorModelID,
				"config_revision", candidate.BudgetConfigRevision, "budget_source", candidate.BudgetSource,
				"window_source", candidate.WindowSource, "window_tokens", *candidate.WindowTokens,
				"usable_tokens", *candidate.UsableTokens, "reserve_tokens", candidate.ReserveTokens)
		}
	}
	scope.ModelID, scope.WindowTokens, scope.UsableTokens = best.VendorModelID, *denominator.WindowTokens, *denominator.UsableTokens
	if deps.Log != nil {
		deps.Log.Debug("context.pool.selected", "module", "bridge", "conversation_id", id, "pool_id", pool.ID,
			"model_id", best.VendorModelID, "members", scope.Members, "admissible", scope.Admissible,
			"window_tokens", scope.WindowTokens, "usable_tokens", scope.UsableTokens, "elapsed_ms", time.Since(started).Milliseconds())
	}
	validate := func(ctx context.Context) bool {
		confirmedPool, confirmedMembers, err := deps.RoutePools.Members(ctx, choice)
		if err != nil || !reflect.DeepEqual(pool, confirmedPool) || !reflect.DeepEqual(members, confirmedMembers) {
			return false
		}
		confirmedViews, err := contextwindow.PoolWindowEvidence(ctx, reader, id)
		return err == nil && reflect.DeepEqual(views, confirmedViews)
	}
	return best, denominator, scope, &poolBudgetCapture{reader: budgets, routes: routes, read: read, validateEvidence: validate}
}

// inputOnly is the reading when no window applies (no admissible pool member):
// the size alone; the scope's Reason says why there is no percentage.
func inputOnly(ctx context.Context, deps Deps, reader seam.UsageContextReader, conversationID seam.OpaqueID) seam.ContextWindowMeasurement {
	out := seam.ContextWindowMeasurement{Status: seam.ContextStatusUnavailable, Reason: "window_unknown", ConversationID: conversationID}
	if tokens, view, ok := contextwindow.LatestInputCount(ctx, reader, conversationID); ok {
		out.Status, out.MeasurementSource, out.InputTokens = seam.ContextStatusObserved, seam.ContextMeasurementRouteInventory, &tokens
		out.AttemptID, out.ObservedAt = view.Attribution.AttemptID, &view.LastObservation.ObservedAt
		out.WindowEvidence = contextwindow.InputOnlyWindowEvidence(view)
		if out.WindowEvidence != nil {
			out.WindowAttemptID, out.WindowObservedAt = view.Attribution.AttemptID, out.WindowEvidence.ObservedAt
		}
		return out
	}
	// Without an admissible member there is no selected execution mode or
	// provider-view target to estimate. An observed count may still stand alone.
	return out
}

// nextRequestEstimate replaces a reading without usage by Gormlin's estimate
// of the next request against the target's window (the pool rule's window for
// a pool member). The prior reason stays, so "no request yet" is still known.
func nextRequestEstimate(ctx context.Context, deps Deps, target contextwindow.Target, prior seam.ContextWindowMeasurement,
	window *contextbudget.Window) seam.ContextWindowMeasurement {
	estimate, err := estimateNext(ctx, deps, target)
	if err != nil {
		prior.Reason = estimateFailureReason(err)
		return prior
	}
	resolved, model := contextwindow.TargetWindow(ctx, deps.ModelDiscovery, target)
	if window != nil {
		resolved = *window
	}
	// A native route that cannot resume its thread does not send the whole
	// saved transcript: it imports history up to its import budget. The
	// estimate counts what that request would carry, not the transcript.
	input := estimate.InputTokens
	if history, budget := input-estimate.ToolTokens, seam.NativeHistoryImportTokens(resolved.Tokens); estimate.ExecutionMode == seam.ExecutionModeNativeAgent && budget > 0 && history > budget {
		input = estimate.ToolTokens + budget
		if deps.Log != nil {
			deps.Log.Debug("usage context estimate bounded to the native history import", "module", string(seam.ModuleUsage),
				"conversation_id", target.ConversationID, "saved_history_tokens", history, "import_budget_tokens", budget,
				"window_tokens", resolved.Tokens, "tool_tokens", estimate.ToolTokens, "estimate_tokens", input)
		}
	}
	out := prior
	out.Status, out.MeasurementSource = seam.ContextStatusEstimated, seam.ContextMeasurementNextRequestEstimate
	out.ConversationID, out.InputTokens, out.ModelID = target.ConversationID, &input, model
	out.AttemptID, out.ObservedAt = "", nil
	// Window-only failures still retain exact request evidence independently
	// of whether that request returned a usable input count.
	if (out.WindowTokens == nil || *out.WindowTokens <= 0) && resolved.Tokens > 0 {
		resolved.Apply(&out)
	}
	return out
}

func estimateNext(ctx context.Context, deps Deps, target seam.ContextWindowTarget) (seam.ContextRequestEstimate, error) {
	estimator, ok := deps.Authority.(seam.UsageContextEstimator)
	if !ok {
		return seam.ContextRequestEstimate{}, seam.ContextRequestEstimateUnavailableError{Reason: seam.ContextEstimatePreparationUnavailable}
	}
	return estimator.EstimateNextRequest(ctx, target)
}

func estimateFailureReason(err error) string {
	var unavailable seam.ContextRequestEstimateUnavailableError
	switch {
	case errors.Is(err, context.Canceled):
		return "estimate_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "estimate_timeout"
	case errors.As(err, &unavailable):
		switch unavailable.Reason {
		case seam.ContextEstimateTargetUnavailable, seam.ContextEstimateCoordinateChanged,
			seam.ContextEstimateActiveOperation, seam.ContextEstimateNativeContextUnavailable,
			seam.ContextEstimateCheckpointUnavailable, seam.ContextEstimateConfigurationChanged,
			seam.ContextEstimatePreparationUnavailable:
			return string(unavailable.Reason)
		}
	}
	return string(seam.ContextEstimatePreparationUnavailable)
}
