package providerhost

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The account arm of source models. Admin resolves the
// account's active lease, then reaches the provider's shared listing pipe.
//
// This arm never widens what a route can do. It selects among the arms that
// already exist and reports a typed cause for every route this host cannot list,
// naming which route it was: the 2026-09-22 15:45 failure was an enrolled Claude
// subscription account answering "unsupported" while the identical source listed
// models in onboarding, and the fix is the selection below, not a new protocol.

type sourceModelsArm int

const (
	// sourceModelsArmNone is a registered route type with no listing protocol in
	// this host. It is a stated fact about the host, never about the credential.
	sourceModelsArmNone sourceModelsArm = iota
	// sourceModelsArmAnthropicSignIn lists api.anthropic.com/v1/models with the
	// configured Claude sign-in file — the source onboarding already lists with.
	sourceModelsArmAnthropicSignIn
	// sourceModelsArmCodexAppServer asks the Codex program through model/list.
	sourceModelsArmCodexAppServer
	// sourceModelsArmOllamaEndpoint reads /api/tags on the ROUTE's own endpoint.
	sourceModelsArmOllamaEndpoint
	// sourceModelsArmAccountCredential needs the account's own key material, which
	// only the credential authority holds. It is injected; see accountCredential.
	sourceModelsArmAccountCredential
)

// sourceModelsArmFor maps a registered route type onto the listing arm that
// already implements it. It is the one place that mapping is made, so the
// resolver and the dispatcher cannot disagree about which routes are listable.
func sourceModelsArmFor(routeTypeID string) sourceModelsArm {
	switch routeTypeID {
	case providerconfig.RouteTypeAnthropicSubscriptionMessages:
		return sourceModelsArmAnthropicSignIn
	case providerconfig.RouteTypeOpenAISubscriptionResponses:
		return sourceModelsArmAccountCredential
	case providerconfig.RouteTypeOpenAISubscriptionAppServer:
		return sourceModelsArmCodexAppServer
	case providerconfig.RouteTypeOllamaLocalProxy, providerconfig.RouteTypeOllamaSubscriptionLocalRelay:
		return sourceModelsArmOllamaEndpoint
	case providerconfig.RouteTypeAnthropicAPIMessages, providerconfig.RouteTypeOpenAIAPIHTTP,
		providerconfig.RouteTypeGeminiAPIGenerateContent, providerconfig.RouteTypeOllamaSubscriptionCloudHTTP,
		providerconfig.RouteTypeOpenAICompatHTTP:
		return sourceModelsArmAccountCredential
	default:
		// RT-ANTHROPIC-SUBSCRIPTION-CLI and any later registration: no listing
		// protocol here until one is built for it.
		return sourceModelsArmNone
	}
}

// AccountCredentialLister lists one enrolled account's models with the credential
// the credential authority holds for that account. It takes the resolved route,
// never a credential from this command's caller, and any material it resolves
// stays inside its own frame. A nil lister is a valid, unwired state: the
// affected route reports unsupported rather than an inventory nobody observed.
type AccountCredentialLister func(ctx context.Context, route SourceModelsAccountRoute) ([]seam.ProviderModel, error)

// WithRuntimeAccountModels lists through the exact already-active account route.
// It leases the account's route generation and passes that lease's credential
// directly to the adapter. No credential is re-resolved or retained here.
func WithRuntimeAccountModels(runtime *providerruntime.Registry) SourceModelsOption {
	return func(c *SourceModelsCommand) {
		if c != nil {
			c.runtime = runtime
		}
	}
}

// WithRouteModelDiscovery retains enrolled-route inventories with exact
// observation IDs. The same listing supplies Chat choices and send admission.
func WithRouteModelDiscovery(discovery *modeldiscovery.Authority) SourceModelsOption {
	return func(c *SourceModelsCommand) {
		if c != nil {
			c.modelDiscovery = discovery
		}
	}
}

// WithAccountCredentialLister wires the key-bearing account routes.
func WithAccountCredentialLister(lister AccountCredentialLister) SourceModelsOption {
	return func(c *SourceModelsCommand) {
		if c == nil || lister == nil {
			return
		}
		c.accountCredential = lister
	}
}

// listAccountArm dispatches to the one existing implementation of this route's
// listing. Each arm's own file owns its protocol, its bounds and its causes.
func (c *SourceModelsCommand) listAccountArm(ctx context.Context, request seam.SourceModelsRequest,
	route *SourceModelsAccountRoute, arm sourceModelsArm) ([]seam.ProviderModel, seam.SourceModelsCause, string) {
	if c.runtime != nil {
		models, generation, cause := c.listRuntimeAccount(ctx, request, route)
		route.CredentialGeneration = generation
		if cause != "" {
			return nil, cause, "account_runtime_listing"
		}
		return models, "", "account_runtime_listing"
	}
	switch arm {
	case sourceModelsArmAnthropicSignIn:
		return nil, seam.SourceModelsCauseUnsupported, "account_runtime_unavailable"
	case sourceModelsArmCodexAppServer:
		return nil, seam.SourceModelsCauseUnsupported, "account_runtime_unavailable"
	case sourceModelsArmOllamaEndpoint:
		if route.BaseURL == "" {
			// The route carries no endpoint of its own. Nothing is guessed: a
			// default origin here would contact a host the operator never named.
			return nil, seam.SourceModelsCauseUnsupported, "account_route_endpoint_absent"
		}
		cloud := route.RouteTypeID == providerconfig.RouteTypeOllamaSubscriptionLocalRelay
		if cloud && credentialsource.ProbeOllamaLocalAccount(ctx, route.BaseURL) != nil {
			return nil, seam.SourceModelsCauseProviderUnavailable, "ollama_relay_qualification"
		}
		route.ListingAttempted = true
		models, cause := c.listOllama(ctx, route.BaseURL, "", cloud)
		// One Ollama is one account with a local route and a cloud relay route.
		// Each route lists the models it serves: the relay the ones the daemon
		// forwards, the local route the ones held on this computer. Both used to
		// list the daemon's whole inventory with the other route's models marked
		// unavailable, which showed every model twice in the one account.
		served := models[:0]
		for _, model := range models {
			if remote := model.RemoteHost != "" || model.RemoteModel != ""; remote == cloud {
				served = append(served, model)
			}
		}
		return served, cause, "ollama_route_endpoint"
	case sourceModelsArmAccountCredential:
		if c.accountCredential == nil {
			return nil, seam.SourceModelsCauseUnsupported, "account_credential_unwired"
		}
		route.ListingAttempted = true
		models, err := c.accountCredential(ctx, *route)
		if err != nil {
			cause, detail := accountCause(ctx, err)
			return nil, cause, detail
		}
		return models, "", "account_credential"
	default:
		return nil, seam.SourceModelsCauseUnsupported, "account_route_listing_absent"
	}
}

func (c *SourceModelsCommand) listRuntimeAccount(ctx context.Context, request seam.SourceModelsRequest, route *SourceModelsAccountRoute) ([]seam.ProviderModel, int64, seam.SourceModelsCause) {
	if route.RouteInstanceID == "" || route.AccountID == "" || route.RouteTypeID == "" ||
		route.CredentialReferenceID == "" || route.RouteGeneration < 1 || route.ConfigRevision == 0 {
		return nil, 0, seam.SourceModelsCauseUnsupported
	}
	if c.modelDiscovery != nil {
		route.ListingAttempted = true
		observed, err := c.modelDiscovery.RefreshRoute(ctx, route.ConfigRevision, modeldiscovery.RouteCoordinate{
			AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.RouteInstanceID),
			RouteTypeID: seam.OpaqueID(route.RouteTypeID), RouteGeneration: route.RouteGeneration,
			CredentialReference: seam.CredentialReferenceID(route.CredentialReferenceID),
		})
		route.ObservationID = observed.ID
		route.CredentialGeneration = observed.CredentialGeneration
		if observed.FinishedAt != nil {
			route.ObservationTime = observed.FinishedAt.Format(time.RFC3339Nano)
		}
		if err != nil {
			route.CauseDetail = c.logRouteDiscoveryFailure(request, route, observed, err)
			return nil, observed.CredentialGeneration, discoverySourceCause(route.CauseDetail)
		}
		return observed.Models, observed.CredentialGeneration, ""
	}
	lease, err := c.runtime.AcquireRoute(ctx,
		providerruntime.ResourceKey{RouteInstanceID: seam.OpaqueID(route.RouteInstanceID), Generation: route.RouteGeneration},
		seam.OpaqueID(route.AccountID), seam.OpaqueID(route.RouteTypeID), seam.CredentialReferenceID(route.CredentialReferenceID))
	if err != nil || lease == nil {
		code := "lease_nil"
		var runtimeErr *providerruntime.Error
		if errors.As(err, &runtimeErr) {
			code = runtimeErr.Code
		} else if err != nil {
			code = "lease_error"
		}
		c.log.Debug("source models runtime lease refused", "module", "providerhost",
			"operation_id", string(request.CommandID), "account_id", route.AccountID,
			"route_instance_id", route.RouteInstanceID, "route_generation", route.RouteGeneration,
			"expected_revision", route.ConfigRevision, "cause_type", code)
		return nil, 0, routeRuntimeCause(ctx, err)
	}
	defer lease.Release(context.Background())
	active := lease.Snapshot()
	if active.Key.RouteInstanceID != seam.OpaqueID(route.RouteInstanceID) ||
		active.Key.Generation != route.RouteGeneration || active.AccountID != seam.OpaqueID(route.AccountID) ||
		active.RouteType != seam.OpaqueID(route.RouteTypeID) ||
		active.CredentialReference != seam.CredentialReferenceID(route.CredentialReferenceID) {
		return nil, active.CredentialGeneration, seam.SourceModelsCauseUnsupported
	}
	route.ListingAttempted = true
	listing, err := lease.DiscoverModels(ctx)
	if err != nil {
		detail := "adapter_listing_failed"
		var listingError *onboardingkey.Error
		if errors.As(err, &listingError) {
			detail = listingError.Cause
		} else if strings.HasPrefix(err.Error(), "anthropic: model listing ") {
			// This adapter returns only fixed diagnostic text and numeric status,
			// never a provider body or credential.
			detail = err.Error()
		}
		c.log.Debug("source models runtime discovery failed", "module", "providerhost",
			"operation_id", string(request.CommandID), "account_id", route.AccountID,
			"route_instance_id", route.RouteInstanceID, "route_generation", route.RouteGeneration,
			"credential_generation", active.CredentialGeneration,
			"detail", detail, "context_cancelled", ctx.Err() != nil)
		// The reply names the same fixed cause the coordinated refresh would:
		// an answered 429 is provider_http_429, never provider_unavailable.
		route.CauseDetail = causeToken(modeldiscovery.ListingFailureCause(err))
		return nil, active.CredentialGeneration, routeRuntimeCause(ctx, err)
	}
	if len(listing.Models) > seam.ProviderModelLimit {
		return nil, active.CredentialGeneration, seam.SourceModelsCauseInventoryInvalid
	}
	return listing.Models, active.CredentialGeneration, ""
}

func routeRuntimeCause(ctx context.Context, err error) seam.SourceModelsCause {
	var runtimeErr *providerruntime.Error
	if errors.As(err, &runtimeErr) {
		switch runtimeErr.Code {
		case "ERR-RUNTIME-ROUTE-CREDENTIAL", "ERR-RUNTIME-CREDENTIAL-EXPIRED":
			return seam.SourceModelsCauseCredentialAbsent
		case "ERR-RUNTIME-REVISION-STALE", "ERR-RUNTIME-RESOURCE-UNAVAILABLE",
			"ERR-RUNTIME-ROUTE-IDENTITY", "ERR-RUNTIME-DISCOVERY-UNAVAILABLE":
			return seam.SourceModelsCauseUnsupported
		}
	}
	return sourceModelsCause(ctx, err)
}

// accountCause maps a resolution or listing failure onto the closed reply
// vocabulary, keeping the host-side cause name for the debug line only.
func accountCause(ctx context.Context, err error) (seam.SourceModelsCause, string) {
	var resolution *accountRouteError
	if errors.As(err, &resolution) {
		return resolution.cause, resolution.detail
	}
	cause := sourceModelsCause(ctx, err)
	var listing *sourceModelsListingError
	if errors.As(err, &listing) {
		return cause, "account_listing_refused"
	}
	var signIn *signInListingError
	if errors.As(err, &signIn) {
		return cause, signIn.detail
	}
	return cause, "account_listing_failed"
}

// logAccount is the account arm's decision point: which account, which route it
// resolved, which arm answered, and why. No credential, no path, no env name and
// no provider text reaches this line.
func (c *SourceModelsCommand) logAccount(request seam.SourceModelsRequest, routeTypeID, routeInstanceID string,
	cause seam.SourceModelsCause, detail string, durationMS int64) {
	c.log.Debug("source models account listing", "module", "providerhost",
		"operation_id", string(request.CommandID), "account_id", request.AccountID,
		"requested_route_instance_id", request.RouteInstanceID,
		"route_type_id", routeTypeID, "route_instance_id", routeInstanceID,
		"state", sourceModelsState(cause == ""), "cause_type", string(cause),
		"detail", detail, "duration_ms", durationMS)
}
