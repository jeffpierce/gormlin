package providerhost

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The account half of source models resolves an
// ENROLLED account's own route from the configuration authority. The page states
// an account_id and optionally an exact route_instance_id; route type, endpoint,
// executable and credential policy are machine facts this host reads for itself.
//
// This file reads only the non-secret desired graph. It resolves no credential,
// opens no credential file, reads no environment variable and contacts no
// provider; the arms in source_models_account.go do that, each through the
// listing path that already owns it.

// SourceModelsAccountRoute is the resolved, non-secret route an account will be
// listed through. Every field is a machine fact from the desired graph.
type SourceModelsAccountRoute struct {
	AccountID             string
	AccountLabel          string
	VendorID              string
	RouteInstanceID       string
	RouteTypeID           string
	RouteGeneration       int
	ConfigRevision        uint64
	CredentialReferenceID string
	CredentialGeneration  int64
	ObservationID         seam.OpaqueID
	ObservationTime       string
	ListingAttempted      bool
	ServedFrom            string
	Age                   string
	// BaseURL is the route's own configured origin for an HTTP route, empty
	// otherwise. It is never taken from the request.
	BaseURL string
	// Executable is the route's own configured program for a process route,
	// empty otherwise. It is never taken from the request.
	Executable string
	// Compat is the route's saved settings and LaneClass its billing lane's
	// class, for an OpenAI-compatible route only: what the request-class rule
	// (providerconfig.CompatRequestClass) decides from.
	Compat    *providerconfig.CompatSettings
	LaneClass string
	// CauseDetail is the listing's fixed host cause token when it failed
	// (for example provider_http_429 or refresh_timeout); never provider text.
	CauseDetail string
}

// AccountRouteResolver resolves one enrolled account's sole listing route. It is
// injected so this command keeps one reader of the desired graph and so a host
// without a provider graph leaves the account form unsupported rather than
// reporting an inventory it never observed.
type AccountRouteResolver func(ctx context.Context, accountID string) (SourceModelsAccountRoute, error)
type AccountRouteSelector func(ctx context.Context, accountID, routeInstanceID string) (SourceModelsAccountRoute, error)

// accountRouteError carries a closed reply cause plus the host-side cause name
// for the debug line. Its text is a cause name, never provider text.
type accountRouteError struct {
	cause  seam.SourceModelsCause
	detail string
}

func (e *accountRouteError) Error() string { return e.detail }

func accountRouteFailure(cause seam.SourceModelsCause, detail string) error {
	return &accountRouteError{cause: cause, detail: detail}
}

// WithEnrolledAccounts wires the account form to the configuration authority's
// desired provider graph. A nil authority leaves the form unsupported.
func WithEnrolledAccounts(authority *config.Authority) SourceModelsOption {
	return func(c *SourceModelsCommand) {
		if c == nil || authority == nil {
			return
		}
		resolve := func(ctx context.Context, accountID, routeInstanceID string) (SourceModelsAccountRoute, error) {
			snapshot, err := authority.Read(ctx)
			if err != nil {
				return SourceModelsAccountRoute{}, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_config_unavailable")
			}
			if snapshot.Config.Providers == nil {
				return SourceModelsAccountRoute{}, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_graph_absent")
			}
			return resolveAccountRouteSelected(snapshot.Config.Providers.Desired, snapshot.Config.Providers.RouteGenerations,
				snapshot.Revision, accountID, routeInstanceID)
		}
		c.accounts = func(ctx context.Context, accountID string) (SourceModelsAccountRoute, error) {
			return resolve(ctx, accountID, "")
		}
		c.accountsExact = resolve
	}
}

// resolveAccountRoute is the whole decision, expressed over the desired graph
// alone so it is exercisable at value level with no stored data and no provider.
func resolveAccountRoute(desired providerconfig.Desired, generations map[string]int, configRevision uint64, accountID string) (SourceModelsAccountRoute, error) {
	return resolveAccountRouteSelected(desired, generations, configRevision, accountID, "")
}

func resolveAccountRouteSelected(desired providerconfig.Desired, generations map[string]int, configRevision uint64, accountID, routeInstanceID string) (SourceModelsAccountRoute, error) {
	var zero SourceModelsAccountRoute
	if accountID == "" {
		return zero, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_id_absent")
	}
	account, found := providerconfig.Account{}, false
	for _, candidate := range desired.Accounts {
		if candidate.ID == accountID {
			account, found = candidate, true
			break
		}
	}
	if !found {
		// The account this surface named is not in the graph. That is a stated
		// coordinate this host cannot re-derive, exactly as an unknown source_id is.
		return zero, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_absent")
	}
	if !account.Enabled {
		return zero, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_disabled")
	}
	// An account can own several route instances. The account-only request cannot
	// choose between them, so silently taking the first would violate exact route
	// identity. Without an explicit route ID this form resolves only when there is
	// one enabled route.
	var selected *providerconfig.Route
	for i := range desired.Routes {
		route := desired.Routes[i]
		if route.AccountID != accountID || !route.Enabled {
			continue
		}
		if routeInstanceID != "" && route.ID != routeInstanceID {
			continue
		}
		if selected != nil {
			return zero, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_route_ambiguous")
		}
		selected = &desired.Routes[i]
	}
	if selected != nil && sourceModelsArmFor(selected.TypeID) != sourceModelsArmNone {
		return accountRouteFrom(desired, account, *selected, generations, configRevision)
	}
	if selected != nil {
		// An enrolled, enabled route whose registered type has no listing
		// protocol in this host. Honest and specific: the route is named.
		resolved, _ := accountRouteFrom(desired, account, *selected, generations, configRevision)
		return resolved, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_route_listing_absent")
	}
	return zero, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_route_absent")
}

func accountRouteFrom(desired providerconfig.Desired, account providerconfig.Account, route providerconfig.Route, generations map[string]int, configRevision uint64) (SourceModelsAccountRoute, error) {
	resolved := SourceModelsAccountRoute{AccountID: account.ID, AccountLabel: account.Label,
		VendorID: account.VendorID, RouteInstanceID: route.ID, RouteTypeID: route.TypeID,
		RouteGeneration: generations[route.ID], ConfigRevision: configRevision}
	if resolved.RouteGeneration < 1 {
		return resolved, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_route_generation_absent")
	}
	laneID, _, policyErr := providerconfig.EffectiveRoutePolicy(route, desired.Bindings)
	if policyErr != nil {
		return resolved, accountRouteFailure(seam.SourceModelsCauseUnsupported, "account_route_policy_unresolved")
	}
	if route.TypeID == providerconfig.RouteTypeOpenAICompatHTTP {
		if compat, err := providerconfig.DecodeCompatSettings(route.Settings); err == nil {
			resolved.Compat = &compat
		}
		for _, lane := range desired.BillingLanes {
			if lane.ID == laneID {
				resolved.LaneClass = lane.IntendedClass
			}
		}
	}
	for _, reference := range desired.Credentials {
		if reference.ID == route.CredentialID && reference.AccountID == account.ID && reference.Enabled {
			resolved.CredentialReferenceID = reference.ID
			break
		}
	}
	if resolved.CredentialReferenceID == "" {
		return resolved, accountRouteFailure(seam.SourceModelsCauseCredentialAbsent, "account_credential_reference_absent")
	}
	// The route's own settings, never the request's. Unparseable settings leave
	// both locators empty; the arm then reports its own unsupported cause rather
	// than contacting a guessed endpoint or launching a guessed program.
	var settings struct {
		BaseURL    string `json:"base_url"`
		Executable string `json:"executable"`
	}
	if len(route.Settings) > 0 && json.Unmarshal(route.Settings, &settings) == nil {
		resolved.BaseURL, resolved.Executable = settings.BaseURL, settings.Executable
	}
	return resolved, nil
}
