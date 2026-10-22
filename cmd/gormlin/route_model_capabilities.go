package main

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A successful retained row supplies facts about this exact selected model.
// Neither a missing row nor a failed refresh decides model eligibility.
func attachRouteModelObservation(choice *seam.RouteModelCoordinate, observed modeldiscovery.RouteSnapshot) {
	receipt := observed.LastSuccess
	if receipt != nil && receipt.Outcome == modeldiscovery.Success && receipt.FinishedAt != nil &&
		receipt.Route == observed.RequestedRoute && receipt.CredentialGeneration > 0 &&
		receipt.Route.AccountID == choice.AccountID && receipt.Route.RouteInstanceID == choice.RouteInstanceID &&
		receipt.Route.RouteTypeID == choice.RouteTypeID && receipt.Route.RouteGeneration == choice.RouteGeneration &&
		receipt.Route.CredentialReference == choice.CredentialReference {
		for _, model := range receipt.Models {
			if model.ID == choice.VendorModelID {
				choice.ObservationID = receipt.ID
				choice.ObservationAt = *receipt.FinishedAt
				choice.ObservationProvenance = seam.RouteModelObservationRetained
				choice.CredentialGeneration = receipt.CredentialGeneration
				choice.Capabilities = withOutputTokenLimit(seam.CloneModelCapabilities(model.Capabilities), model.OutputTokenLimit)
				return
			}
		}
	}
	// Preserve a caller's genuine historical receipt as provenance only. It
	// cannot lend another model its capabilities or manufacture new facts.
	if at, ok := routeModelObservationTime(choice.RouteModelIntent, observed); ok {
		choice.ObservationAt = at
		choice.ObservationProvenance = seam.RouteModelObservationRetained
	}
}

// withOutputTokenLimit carries the listed output ceiling of this exact model
// into the accepted coordinate, so the adapter can lower max_tokens to what the
// model accepts instead of sending a request the provider must reject.
func withOutputTokenLimit(capabilities *seam.ModelCapabilities, limit *int64) *seam.ModelCapabilities {
	if limit == nil || *limit <= 0 {
		return capabilities
	}
	if capabilities == nil {
		capabilities = &seam.ModelCapabilities{}
	}
	value := *limit
	capabilities.OutputTokenLimit = &value
	return capabilities
}

func routeModelObservationTime(expected seam.RouteModelIntent, observed modeldiscovery.RouteSnapshot) (time.Time, bool) {
	for _, receipt := range []*modeldiscovery.RouteObservation{observed.LatestAttempt, observed.LastSuccess} {
		if receipt != nil && receipt.ID == expected.ObservationID &&
			receipt.CredentialGeneration == expected.CredentialGeneration && receipt.FinishedAt != nil {
			return *receipt.FinishedAt, true
		}
	}
	return time.Time{}, false
}
