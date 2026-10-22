package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// routeModelChoiceReader qualifies account, route, payer and mode against the
// current provider graph. Retained inventory adds provenance when available;
// it never decides whether the selected model may be sent to the provider.
// The message authority then leases the exact route and credential generation.
func routeModelChoiceReader(authority *config.Authority, inventory *modeldiscovery.Authority) func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
	return func(ctx context.Context, _ seam.ConfigRevision, expected seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		var zero seam.RouteModelCoordinate
		var noMetadata seam.UsageBindingMetadata
		if authority == nil {
			return zero, noMetadata, routeModelError(seam.CodePolicyUnavailable, "route_authority_unavailable")
		}
		if expected.AccountID == "" || expected.RouteInstanceID == "" || expected.RouteTypeID == "" ||
			expected.BillingLaneID == "" || expected.VendorModelID == "" || !expected.ExecutionMode.Valid() {
			return zero, noMetadata, routeModelError(seam.CodeModelSelectionHold, "route_choice_incomplete")
		}
		snapshot, err := authority.Read(ctx)
		if err != nil {
			return zero, noMetadata, routeModelError(seam.CodePolicyUnavailable, "configuration_read_failed")
		}
		current, err := currentRouteModelIntent(snapshot, expected)
		if err != nil {
			// Name a disabled or removed account or route (providerhost) before
			// falling back to the generic sentence.
			if named := providerhost.ExplainRouteChoice(snapshot, expected); named != nil {
				return zero, noMetadata, named
			}
			return zero, noMetadata, routeModelError(seam.CodeRouteUnavailable, "selected_route_unavailable")
		}
		metadata, err := config.RouteModelMetadata(snapshot.Config, current)
		if err != nil {
			return zero, noMetadata, routeModelError(seam.CodeRouteUnavailable, "selected_route_unavailable")
		}
		choice := seam.RouteModelCoordinate{RouteModelIntent: current, ObservationProvenance: seam.RouteModelObservationUnavailable}
		if inventory != nil {
			observed, err := inventory.ReadRoute(ctx, snapshot.Revision, modeldiscovery.RouteCoordinate{
				AccountID: current.AccountID, RouteInstanceID: current.RouteInstanceID,
				RouteTypeID: current.RouteTypeID, RouteGeneration: current.RouteGeneration,
				CredentialReference: current.CredentialReference,
			})
			if err == nil {
				attachRouteModelObservation(&choice, observed)
			}
		}
		return choice, metadata, nil
	}
}

// A picker row is a choice of account, route, payer, mode and model. Snapshot
// revisions, route generations and credential references are runtime facts; a
// new generation of the same chosen route must not make the picker row stale.
func currentRouteModelIntent(snapshot config.Snapshot, selected seam.RouteModelIntent) (seam.RouteModelIntent, error) {
	return config.ResolveRouteModelIntent(snapshot, selected)
}

func routeModelError(code seam.Code, cause string) *seam.TypedError {
	message := "The selected provider route is unavailable for this message."
	switch cause {
	case "route_choice_incomplete":
		message = "Choose a provider account, route, and model before sending."
	case "configuration_read_failed", "route_authority_unavailable":
		message = "Gormlin could not read the current provider settings for this message."
	case "selected_route_unavailable":
		message = "The selected provider account or route is no longer available."
	}
	return &seam.TypedError{Code: code, Phase: seam.PhaseValidation,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         message,
		UnderlyingCause: seam.UnderlyingCause{Source: "route_model_choice", Type: cause, Message: fmt.Sprintf("code=%s", code)}}
}
