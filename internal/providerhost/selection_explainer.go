package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MissingBindingExplainer names why a selected model binding is not in the
// active runtime, from the saved graph and the runtime's own unavailable
// routes: its account was disabled or removed, its route or model was switched
// off, or its route is unavailable (with that route's observed message). Saved
// conversation choices, heartbeat routes and standing agents that name a
// disabled account get that sentence instead of a generic "binding missing".
// It returns nil when none of these explains it; the caller keeps its own.
func MissingBindingExplainer(authority *config.Authority, resources *Resources) func(context.Context, seam.OpaqueID) *seam.TypedError {
	return func(ctx context.Context, bindingID seam.OpaqueID) *seam.TypedError {
		if authority == nil || bindingID == "" {
			return nil
		}
		snapshot, err := authority.Read(ctx)
		if err != nil {
			return nil
		}
		var unavailable []providerruntime.RouteUnavailable
		if resources != nil && resources.Runtime != nil {
			unavailable = resources.Runtime.Diagnostics().Unavailable
		}
		return explainSelection(snapshot, unavailable, "", "", string(bindingID))
	}
}

// ExplainRouteChoice names why a saved route-and-model choice (a model-free
// route's picker row) no longer resolves: its account was disabled or
// removed, or its route was switched off or removed.
func ExplainRouteChoice(snapshot config.Snapshot, intent seam.RouteModelIntent) *seam.TypedError {
	return explainSelection(snapshot, nil, string(intent.AccountID), string(intent.RouteInstanceID), "")
}

func explainSelection(snapshot config.Snapshot, unavailable []providerruntime.RouteUnavailable, accountID, routeID, bindingID string) *seam.TypedError {
	if snapshot.Config.Providers == nil {
		return nil
	}
	d := snapshot.Config.Providers.Desired
	var binding *providerconfig.Binding
	if bindingID != "" {
		for i := range d.Bindings {
			if d.Bindings[i].ID == bindingID {
				binding = &d.Bindings[i]
			}
		}
		if binding == nil {
			return selectionError(seam.CodeBindingMissing, seam.RefusalTargetNotFound, "selected_model_removed",
				"The model this conversation uses is no longer set up in Admin > Providers (its account or model was removed). Choose another model.")
		}
		routeID = binding.RouteID
	}
	var route *providerconfig.Route
	for i := range d.Routes {
		if d.Routes[i].ID == routeID {
			route = &d.Routes[i]
		}
	}
	if route != nil {
		accountID = route.AccountID
	}
	var account *providerconfig.Account
	for i := range d.Accounts {
		if d.Accounts[i].ID == accountID {
			account = &d.Accounts[i]
		}
	}
	if account == nil {
		return selectionError(seam.CodeBindingMissing, seam.RefusalTargetNotFound, "selected_account_removed",
			"The account this conversation uses was removed from Admin > Providers. Choose another model.")
	}
	name := accountDisplayName(snapshot, account.ID)
	switch {
	case !account.Enabled:
		return selectionError(seam.CodeBindingMissing, seam.RefusalPolicyHold, "account_disabled",
			name+" is disabled in Admin > Providers. Enable it there, or choose another model.")
	case route == nil:
		return selectionError(seam.CodeBindingMissing, seam.RefusalTargetNotFound, "selected_route_removed",
			"The route this conversation uses was removed from "+name+" in Admin > Providers. Choose another model.")
	case !route.Enabled:
		return selectionError(seam.CodeBindingMissing, seam.RefusalPolicyHold, "route_disabled",
			"The "+route.Label+" route of "+name+" is switched off in Admin > Providers. Enable the account again, or choose another model.")
	case binding != nil && !binding.Enabled:
		return selectionError(seam.CodeBindingMissing, seam.RefusalPolicyHold, "model_disabled",
			binding.VendorModelID+" is switched off on "+name+" in Admin > Providers. Turn it on there, or choose another model.")
	}
	for _, row := range unavailable {
		if string(row.RouteInstanceID) == route.ID {
			message := row.Message
			if message == "" {
				message = name + "'s route is unavailable (" + row.Cause + ")."
			}
			return selectionError(seam.CodeRouteUnavailable, seam.RefusalProviderUnavailable, "route_unavailable", message)
		}
	}
	return nil
}

func selectionError(code seam.Code, refusal seam.RefusalCause, cause, message string) *seam.TypedError {
	return &seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message, CauseType: refusal,
		UnderlyingCause: seam.UnderlyingCause{Source: "provider-selection", Type: cause, Message: message}}
}
