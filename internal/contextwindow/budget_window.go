package contextwindow

import (
	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// budgetWindow resolves a measured attempt's raw window through the shared
// order (contextbudget.ResolveWindow). inventoryLimit is the qualified
// provider-reported limit, or zero with missing naming why it is absent.
// A missing provider limit never leaves the measurement unmeasured. The attempt
// supplies its configured window and its account's full-input-window opt-in;
// ApplyContextBudget then projects the settings in force over both.
func budgetWindow(routeType seam.OpaqueID, modelID string, inventoryLimit int64, providerSource, missing string,
	a seam.UsageAttribution) contextbudget.Window {
	if inventoryLimit <= 0 {
		providerSource = ""
	}
	return contextbudget.ResolveWindow(contextbudget.WindowInput{RouteTypeID: string(routeType),
		VendorModelID: modelID, Provider: inventoryLimit, ProviderSource: providerSource,
		MissingReason: missing, Configured: a.ContextWindowTokens, FullInputWindow: a.FullInputWindow})
}

// attemptBudget derives the usable budget recorded with an attempt. The
// accepted-operation or current settings replace it via ApplyContextBudget.
func attemptBudget(a seam.UsageAttribution, window int64) (*int64, int64) {
	budget := contextbudget.FromSettings(a.ContextCompaction).ForWindow(
		contextbudget.LimitWindow(window, a.ContextWindowTokens), a.ReplyMaxTokens)
	if !budget.Viable {
		return nil, budget.ReplyReserveTokens
	}
	usable := budget.UsableTokens
	return &usable, budget.ReplyReserveTokens
}
