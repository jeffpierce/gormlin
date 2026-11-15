package contextwindow

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PoolWindowEvidence reads a bounded attempt history once for all members.
// Failure cannot be treated as proof that no request-specific bound exists.
func PoolWindowEvidence(ctx context.Context, reader seam.UsageContextReader, id seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	if reader == nil {
		return nil, errors.New("usage_reader_unavailable")
	}
	recent, ok := reader.(seam.UsageRecentContextReader)
	if !ok {
		return nil, errors.New("recent_usage_unavailable")
	}
	return recent.RecentConversationAttempts(ctx, id, estimateLookback)
}

// PoolCandidate resolves one exact member's denominator, without estimating
// the transcript or dispatching. Its snapshot belongs to this exact member.
func PoolCandidate(id seam.OpaqueID, member routing.MemberRoute, snapshot seam.ContextBudgetSnapshot, views []seam.UsageAttemptView) seam.ContextWindowMeasurement {
	route := member.Route
	missing := ""
	if !member.Listed {
		missing = "model_not_in_route_inventory"
	} else if member.InputTokenLimit <= 0 {
		missing = "model_input_limit_unavailable"
	}
	input := contextbudget.WindowInput{RouteTypeID: string(route.RouteTypeID), VendorModelID: route.VendorModelID,
		Provider: member.InputTokenLimit, ProviderSource: seam.ContextWindowSourceRouteInventory, MissingReason: missing}
	if snapshot.RequestSettings != nil {
		input.Configured, input.FullInputWindow = snapshot.RequestSettings.ContextWindowTokens, snapshot.RequestSettings.FullInputWindow
	}
	target := Target{ConversationID: id, RouteModel: &route}
	var reported requestWindowEvidence
	var native *seam.ContextWindowMeasurement
	for i := range views {
		previous := views[i].Attribution.SelectedRouteModel
		if previous == nil || previous.RouteGeneration != route.RouteGeneration || previous.CredentialGeneration != route.CredentialGeneration || previous.CredentialReference != route.CredentialReference {
			continue
		}
		if views[i].LastObservation != nil && views[i].LastObservation.Scope == "thread_cumulative" {
			m := measureNativeTurn(&views[i], target)
			if m.Status == seam.ContextStatusObserved && m.WindowEvidence != nil && m.WindowEvidence.ObservedTokens != nil {
				native = &m
				break
			}
		} else if requestWindowTargetMatches(target, views[i].Attribution) {
			reported = requestWindowFacts(views[i].LastObservation)
			if reported.window > 0 {
				reported.attemptID = views[i].Attribution.AttemptID
				break
			}
		}
	}
	if native != nil {
		input.Provider, input.ProviderSource = *native.WindowEvidence.ObservedTokens, seam.ContextWindowSourceNativeProvider
	} else if reported.window > 0 {
		input.Provider, input.ProviderSource, input.MissingReason = reported.window, reported.source, string(reported.typed.ObservationReason)
	}
	window := contextbudget.ResolveWindow(input)
	if reported.window > 0 && native == nil {
		window = applyRequestWindowEvidence(window, reported)
	}
	if window.ModelLimit == 0 && member.InputTokenLimit > 0 && input.ProviderSource != seam.ContextWindowSourceRouteInventory {
		window.ModelLimit = member.InputTokenLimit
	}
	m := seam.ContextWindowMeasurement{ConversationID: id, ModelID: route.VendorModelID}
	if native != nil && input.ProviderSource == seam.ContextWindowSourceNativeProvider {
		m.WindowEvidence, m.WindowAttemptID, m.WindowObservedAt = native.WindowEvidence, native.AttemptID, native.WindowObservedAt
	} else if reported.window > 0 {
		m.WindowEvidence, m.WindowAttemptID, m.WindowObservedAt = reported.typed, reported.attemptID, reported.observed
	}
	window.Apply(&m)
	m = contextbudget.ApplyContextBudget(m, snapshot)
	if m.WindowTokens != nil && snapshot.RequestSettings != nil {
		effective := contextbudget.LimitWindow(*m.WindowTokens, snapshot.RequestSettings.ContextWindowTokens)
		if effective < *m.WindowTokens && m.WindowSource != seam.ContextWindowSourcePlannedRequest {
			m.WindowSource, m.WindowSourceReason = seam.ContextWindowSourceConfigured, "operator_configured_override"
			m.WindowCapped, m.WindowLongContextOptIn = "", false
		}
		m.WindowTokens = &effective
	}
	if m.WindowSource == seam.ContextWindowSourceRouteInventory {
		m.ObservationID = route.ObservationID
	}
	return m
}

// ApplyPoolDenominator preserves the input measurement while attaching the
// already selected member's policy, reserve and independent window evidence.
func ApplyPoolDenominator(m, d seam.ContextWindowMeasurement) seam.ContextWindowMeasurement {
	m.WindowTokens, m.ConfiguredWindowTokens, m.UsableTokens, m.ReserveTokens = d.WindowTokens, d.ConfiguredWindowTokens, d.UsableTokens, d.ReserveTokens
	m.WindowEvidence, m.WindowAttemptID, m.WindowObservedAt = d.WindowEvidence, d.WindowAttemptID, d.WindowObservedAt
	m.ObservationID = d.ObservationID
	m.WindowSource, m.WindowSourceReason, m.WindowSourceVendor = d.WindowSource, d.WindowSourceReason, d.WindowSourceVendor
	m.WindowSourceDerived, m.WindowCapped, m.WindowLongContextOptIn = d.WindowSourceDerived, d.WindowCapped, d.WindowLongContextOptIn
	m.WindowModelLimitTokens, m.WindowPriceTierTokens = d.WindowModelLimitTokens, d.WindowPriceTierTokens
	m.WindowChoice, m.WindowFullSource = d.WindowChoice, d.WindowFullSource
	m.BudgetSource, m.BudgetReason, m.BudgetConfigRevision = d.BudgetSource, d.BudgetReason, d.BudgetConfigRevision
	m.BudgetOperationID, m.BudgetStandingAgentID = d.BudgetOperationID, d.BudgetStandingAgentID
	return m
}
