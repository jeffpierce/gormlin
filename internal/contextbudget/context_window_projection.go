package contextbudget

import "github.com/jeffpierce/gormlin/internal/seam"

// ApplyContextBudget projects detached settings over an actual provider-window
// measurement. It never changes provider evidence or turns missing usage into
// an observation.
func ApplyContextBudget(m seam.ContextWindowMeasurement, snapshot seam.ContextBudgetSnapshot) seam.ContextWindowMeasurement {
	m.BudgetSource = snapshot.Source
	m.BudgetReason = snapshotReason(snapshot)
	m.BudgetConfigRevision = snapshot.ConfigRevision.String()
	m.BudgetStandingAgentID = snapshot.StandingAgentID
	m.BudgetOperationID = snapshot.OperationID
	if snapshot.Source == seam.ContextBudgetUnavailable || snapshot.RequestSettings == nil || snapshot.RequestSettings.MaxTokens < 1 {
		m.BudgetSource = seam.ContextBudgetUnavailable
		if snapshot.Source == seam.ContextBudgetUnavailable {
			m.BudgetReason = "budget_settings_unavailable"
		} else {
			m.BudgetReason = "budget_snapshot_invalid"
		}
		m.BudgetConfigRevision = ""
		m.BudgetStandingAgentID = ""
		m.BudgetOperationID = ""
		m.ConfiguredWindowTokens = nil
		m.UsableTokens = nil
		m.ReserveTokens = nil
		m.WindowChoice, m.WindowFullSource = "", ""
		return m
	}
	if snapshot.Source != seam.ContextBudgetCurrent && snapshot.Source != seam.ContextBudgetAccepted {
		m.BudgetSource = seam.ContextBudgetUnavailable
		m.BudgetReason = "budget_source_unrecognized"
		m.ConfiguredWindowTokens = nil
		m.UsableTokens = nil
		m.ReserveTokens = nil
		return m
	}
	m.ConfiguredWindowTokens = cloneTokenCount(snapshot.RequestSettings.ContextWindowTokens)
	m.UsableTokens, m.ReserveTokens = nil, nil
	if m.WindowTokens != nil && m.WindowSource != "" && !ProviderReported(m.WindowSource) {
		// A configured or default window came from the measured request's
		// settings; the settings in force now decide it instead.
		input := WindowInput{MissingReason: m.WindowSourceReason, Configured: snapshot.RequestSettings.ContextWindowTokens,
			FullInputWindow: snapshot.RequestSettings.FullInputWindow}
		if m.WindowSource == seam.ContextWindowSourcePlannedRequest {
			input.Provider, input.ProviderSource = *m.WindowTokens, seam.ContextWindowSourcePlannedRequest
			if m.WindowEvidence != nil && m.WindowEvidence.PlannedTokens != nil && *m.WindowEvidence.PlannedTokens > 0 {
				input.Provider = *m.WindowEvidence.PlannedTokens
			}
		}
		if m.WindowSource == seam.ContextWindowSourceConfigured && m.WindowModelLimitTokens != nil {
			input.Provider = *m.WindowModelLimitTokens
			input.ProviderSource = seam.ContextWindowSourceRouteInventory
		}
		resolved := ResolveWindow(input)
		if input.ProviderSource == seam.ContextWindowSourceRouteInventory && m.WindowPriceTierTokens != nil {
			// The exact model's price line was retained when the operator bound
			// was chosen. This DTO deliberately carries no route for a new lookup.
			resolved.ModelLimit, resolved.PriceTier = input.Provider, *m.WindowPriceTierTokens
			resolved.Vendor = m.WindowSourceVendor
		}
		if m.WindowSource == seam.ContextWindowSourcePlannedRequest && m.WindowModelLimitTokens != nil {
			resolved.ModelLimit = *m.WindowModelLimitTokens
		}
		resolved.Apply(&m)
	}
	// A price-line cap follows the full-window answer in force too: the
	// conversation's choice, else the account's switch.
	m.WindowChoice = snapshot.RequestSettings.WindowChoice
	m.WindowFullSource = snapshot.RequestSettings.FullInputWindowSource
	if m.WindowSource != seam.ContextWindowSourceConfigured {
		ReapplyPriceTier(&m, snapshot.RequestSettings.FullInputWindow)
	}
	if m.WindowTokens == nil || *m.WindowTokens <= 0 {
		// A window always resolves now; an unmeasured reading lacks usage.
		m.BudgetReason = "provider_window_unavailable"
		if !m.HasUsage() {
			m.BudgetReason = "usage_unavailable"
		}
		return m
	}
	window := LimitWindow(*m.WindowTokens, snapshot.RequestSettings.ContextWindowTokens)
	policy := FromSettings(&snapshot.Compaction)
	reserve := policy.Reserve(window, snapshot.RequestSettings.MaxTokens)
	m.ReserveTokens = &reserve
	budget := policy.ForWindow(window, snapshot.RequestSettings.MaxTokens)
	if budget.Viable {
		usable := budget.UsableTokens
		m.UsableTokens = &usable
		if budget.ReserveCapped {
			m.BudgetReason = ReserveCappedReason
		}
	} else {
		m.BudgetReason = "usable_budget_unavailable"
	}
	return m
}

func snapshotReason(snapshot seam.ContextBudgetSnapshot) string {
	if snapshot.Source == seam.ContextBudgetUnavailable {
		return "budget_settings_unavailable"
	}
	return ""
}

func cloneTokenCount(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
