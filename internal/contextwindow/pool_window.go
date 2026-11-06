package contextwindow

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SmallestMemberWindow is the window rule for a pool or Auto choice: the
// smallest raw window among the admissible members (ties go to pool order),
// each resolved through the shared order. member is nil when no member is
// admissible; the scope's Reason then lists each member's cause.
func SmallestMemberWindow(pool routing.Pool, members []routing.MemberRoute) (*seam.RouteModelIntent, contextbudget.Window, seam.ContextWindowScope) {
	scope := seam.ContextWindowScope{PoolID: pool.ID, PoolName: pool.Name, Rule: seam.ContextWindowRuleSmallestMember, Members: len(members)}
	var best *seam.RouteModelIntent
	var bestWindow contextbudget.Window
	var causes []string
	for i := range members {
		m := members[i]
		if m.Cause != "" {
			causes = append(causes, m.Route.VendorModelID+": "+m.Cause)
			continue
		}
		scope.Admissible++
		missing := ""
		switch {
		case !m.Listed:
			missing = "model_not_in_route_inventory"
		case m.InputTokenLimit <= 0:
			missing = "model_input_limit_unavailable"
		}
		window := contextbudget.ResolveWindow(contextbudget.WindowInput{RouteTypeID: string(m.Route.RouteTypeID),
			VendorModelID: m.Route.VendorModelID, Provider: m.InputTokenLimit,
			ProviderSource: seam.ContextWindowSourceRouteInventory, MissingReason: missing})
		if best == nil || window.Tokens < bestWindow.Tokens {
			route := m.Route
			best, bestWindow = &route, window
		}
	}
	if best == nil {
		scope.Reason = "no admissible member"
		if len(causes) > 0 {
			scope.Reason += " (" + strings.Join(causes, "; ") + ")"
		}
		return nil, bestWindow, scope
	}
	scope.ModelID, scope.WindowTokens = best.VendorModelID, bestWindow.Tokens
	return best, bestWindow, scope
}

// TargetWindow resolves a single target's raw window through the shared order
// when no measured request supplies one (the next-request estimate).
func TargetWindow(ctx context.Context, inventory Inventory, target Target) (contextbudget.Window, string) {
	if target.RouteModel != nil {
		choice := *target.RouteModel
		var limit int64
		evidence, missing := lastSuccessfulModelWindow(ctx, inventory, choice)
		if missing == "" {
			limit = evidence.InputTokenLimit
		}
		return budgetWindow(choice.RouteTypeID, choice.VendorModelID, limit, seam.ContextWindowSourceRouteInventory,
			missing, seam.UsageAttribution{}), choice.VendorModelID
	}
	if target.Binding != nil {
		return budgetWindow(target.Binding.RouteTypeID, target.Binding.VendorModelID, 0, "",
			"binding_window_not_measured", seam.UsageAttribution{}), target.Binding.VendorModelID
	}
	return contextbudget.Window{}, ""
}

// LatestInputCount is the conversation's last complete provider-reported
// input count, whichever model served it; ok is false when none exists.
func LatestInputCount(ctx context.Context, reader seam.UsageContextReader, conversationID seam.OpaqueID) (int64, *seam.UsageAttemptView, bool) {
	if reader == nil {
		return 0, nil, false
	}
	var views []seam.UsageAttemptView
	if recent, ok := reader.(seam.UsageRecentContextReader); ok {
		views, _ = recent.RecentConversationAttempts(ctx, conversationID, estimateLookback)
	} else if latest, err := reader.LatestConversationAttempt(ctx, conversationID); err == nil && latest != nil {
		views = []seam.UsageAttemptView{*latest}
	}
	for i := range views {
		obs := views[i].LastObservation
		if views[i].Attribution.ConversationID == conversationID && obs != nil && obs.Scope == "request_cumulative" &&
			obs.Complete && obs.Counters.InputTokens != nil && *obs.Counters.InputTokens >= 0 {
			return *obs.Counters.InputTokens, &views[i], true
		}
	}
	return 0, nil, false
}
