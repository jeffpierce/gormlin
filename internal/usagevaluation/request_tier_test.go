package usagevaluation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMeteredRequestUsesOnlyObservedProviderTier(t *testing.T) {
	evaluator := New(nil, nil, "standard")
	view := seam.UsageAttemptView{
		Attribution: seam.UsageAttribution{
			AttemptID: "attempt-1",
			SelectedBinding: seam.BindingCoordinate{
				AccountID: "account-1", RouteInstanceID: "route-1", VendorModelID: "gpt-6.1-sol",
			},
			Metadata: seam.UsageBindingMetadata{
				VendorID: seam.ProviderVendorOpenAI, BillingLaneID: "lane-1", IntendedClass: "metered-api",
			},
		},
		LastObservation: &seam.UsageObservation{ObservedServiceTier: "priority"},
	}
	request, state, reason := evaluator.requestFor(view)
	if state != "estimable" || reason != "" || request.ServiceTier != "fast" || request.ServiceTierBasis != "provider_observed_service_tier" {
		t.Fatalf("request/state/reason = %+v, %q, %q", request, state, reason)
	}

	view.LastObservation = nil
	_, state, reason = evaluator.requestFor(view)
	if state != "unavailable" || reason != "provider_service_tier_not_observed" {
		t.Fatalf("missing tier state/reason = %q, %q", state, reason)
	}
}

func TestMeteredPublishedPriceDoesNotRequireOptionalBillingLane(t *testing.T) {
	evaluator := New(nil, nil, "standard")
	view := seam.UsageAttemptView{
		Attribution: seam.UsageAttribution{
			AttemptID:       "attempt-api",
			SelectedBinding: seam.BindingCoordinate{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", VendorModelID: "claude-haiku-5-5"},
			Metadata:        seam.UsageBindingMetadata{VendorID: seam.ProviderVendorAnthropic, IntendedClass: "metered-api"},
		},
	}
	request, state, reason := evaluator.requestFor(view)
	if state != "estimable" || reason != "" || request.BillingLaneID != "" || request.VendorModelID != "claude-haiku-5-5" || request.ServiceTier != "standard" || request.ServiceTierBasis != "documented_default_service_tier" {
		t.Fatalf("published-price request/state/reason = %+v, %q, %q", request, state, reason)
	}
}

func TestOpenAIDefaultTierValuesPublishedGPT6LunaWithoutOptionalLane(t *testing.T) {
	evaluator := New(nil, nil, "standard")
	view := seam.UsageAttemptView{
		Attribution: seam.UsageAttribution{
			AttemptID:       "attempt-openai-default",
			SelectedBinding: seam.BindingCoordinate{AccountID: "api-account", RouteInstanceID: "api-route", RouteTypeID: "RT-OPENAI-API-HTTP", VendorModelID: "gpt-6-luna"},
			Metadata:        seam.UsageBindingMetadata{VendorID: seam.ProviderVendorOpenAI, IntendedClass: "metered-api"},
		},
		LastObservation: &seam.UsageObservation{ObservedServiceTier: "default"},
	}
	request, state, reason := evaluator.requestFor(view)
	if state != "estimable" || reason != "" || request.BillingLaneID != "" || request.VendorModelID != "gpt-6-luna" || request.AccountID != "api-account" || request.RouteInstanceID != "api-route" || request.ServiceTier != "standard" || request.ServiceTierBasis != "provider_observed_service_tier" {
		t.Fatalf("published-price request/state/reason = %+v, %q, %q", request, state, reason)
	}
}
