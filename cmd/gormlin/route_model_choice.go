package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// routeModelChoiceReader qualifies account, route, payer and mode against the
// current provider graph. Retained inventory adds provenance when available;
// it never decides whether the selected model may be sent to the provider.
// The message authority then leases the exact route and credential generation.
//
// Every refusal carries the observed cause in UnderlyingCause.Message, which a
// send's rejection receipt logs, and is logged here at debug (module routing)
// with the choice's account and route.
func routeModelChoiceReader(authority *config.Authority, inventory *modeldiscovery.Authority) func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
	log := slog.Default().With(seam.LogKeyModule, string(seam.ModuleRouting))
	return func(ctx context.Context, _ seam.ConfigRevision, expected seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		var zero seam.RouteModelCoordinate
		var noMetadata seam.UsageBindingMetadata
		refuse := func(typed *seam.TypedError) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			log.Debug("routing: route model choice refused", "decision_point", "route_model_choice",
				"account_id", expected.AccountID, "route_instance_id", expected.RouteInstanceID,
				"route_type_id", expected.RouteTypeID, "billing_lane_id", expected.BillingLaneID,
				"execution_mode", expected.ExecutionMode, "code", typed.Code,
				"cause_type", typed.UnderlyingCause.Type, "cause", typed.UnderlyingCause.Message)
			return zero, noMetadata, typed
		}
		if authority == nil {
			return refuse(routeModelError(seam.CodePolicyUnavailable, "route_authority_unavailable",
				errors.New("no configuration authority is composed")))
		}
		if err := incompleteRouteChoice(expected); err != nil {
			return refuse(routeModelError(seam.CodeModelSelectionHold, "route_choice_incomplete", err))
		}
		snapshot, err := authority.Read(ctx)
		if err != nil {
			return refuse(routeModelError(seam.CodePolicyUnavailable, "configuration_read_failed", err))
		}
		current, err := currentRouteModelIntent(snapshot, expected)
		if err != nil {
			// Name a disabled or removed account or route (providerhost) before
			// falling back to the generic sentence.
			if named := providerhost.ExplainRouteChoice(snapshot, expected); named != nil {
				return refuse(named)
			}
			return refuse(routeModelError(seam.CodeRouteUnavailable, "selected_route_unavailable", err))
		}
		choice := seam.RouteModelCoordinate{RouteModelIntent: current, ObservationProvenance: seam.RouteModelObservationUnavailable}
		var listed []seam.ProviderModel
		listingRead := false
		if inventory != nil {
			observed, err := inventory.ReadRoute(ctx, snapshot.Revision, modeldiscovery.RouteCoordinate{
				AccountID: current.AccountID, RouteInstanceID: current.RouteInstanceID,
				RouteTypeID: current.RouteTypeID, RouteGeneration: current.RouteGeneration,
				CredentialReference: current.CredentialReference,
			})
			if err == nil {
				attachRouteModelObservation(&choice, observed)
				if observed.LastSuccess != nil {
					listed, listingRead = observed.LastSuccess.Models, true
				}
			}
		}
		// The class the request carries follows the route's last listing
		// (config.RouteModelRequestMetadata).
		metadata, decision, err := config.RouteModelRequestMetadata(snapshot.Config, current, listed, listingRead)
		if err != nil {
			return refuse(routeModelError(seam.CodeRouteUnavailable, "selected_route_unavailable", err))
		}
		if decision != nil {
			log.Debug("routing: openai-compatible request class resolved", append([]any{"decision_point", "route_model_choice",
				"account_id", current.AccountID, "route_instance_id", current.RouteInstanceID,
				"billing_lane_id", current.BillingLaneID, "vendor_model_id", current.VendorModelID}, decision.LogAttrs()...)...)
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

// incompleteRouteChoice names each part of the choice that is missing, or
// returns nil when the choice names all of them.
func incompleteRouteChoice(choice seam.RouteModelIntent) error {
	var missing []string
	for _, part := range []struct {
		name   string
		absent bool
	}{
		{"account", choice.AccountID == ""}, {"route", choice.RouteInstanceID == ""},
		{"route type", choice.RouteTypeID == ""}, {"billing lane", choice.BillingLaneID == ""},
		{"model", choice.VendorModelID == ""}, {"valid execution mode", !choice.ExecutionMode.Valid()},
	} {
		if part.absent {
			missing = append(missing, part.name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("the choice has no %s", strings.Join(missing, ", "))
}

// routeModelError is the typed refusal: the operator sentence for cause, and
// the observed error as the underlying cause's message.
func routeModelError(code seam.Code, cause string, observed error) *seam.TypedError {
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
		UnderlyingCause: seam.UnderlyingCause{Source: "route_model_choice", Type: cause, Message: observed.Error()}}
}
