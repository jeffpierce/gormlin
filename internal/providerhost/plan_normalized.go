package providerhost

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"strings"
)

func buildNormalizedCommand(ctx context.Context, snapshot config.Snapshot, credentials *credentialauthority.Authority, requalifyCredential string,
	commandID seam.OpaqueID, source string, endpoint *seam.SurfaceEndpoint) (provideractivation.ProviderCommand, error) {
	if credentials == nil {
		return provideractivation.ProviderCommand{}, hold("credential authority is unavailable")
	}
	state := snapshot.Config.Providers.DeepCopy()
	if _, _, err := config.ValidateProviderState(state, providerconfig.DefaultRegistry()); err != nil {
		return provideractivation.ProviderCommand{}, bounded("normalized provider graph", err)
	}
	targets, bindingTargets, err := metadataTargets(state.Desired, state.RouteGenerations)
	if err != nil {
		return provideractivation.ProviderCommand{}, err
	}
	metadata := []credentialauthority.ActivationMetadata{}
	routeGrants := map[string]map[seam.ExecutionMode]int64{}
	excluded := map[string]providerruntime.RouteUnavailable{}
	for _, route := range state.Desired.Routes {
		if route.Enabled {
			if err := providerconfig.RoutePreparationError(route, providerconfig.DefaultRegistry()); err != nil {
				excluded[route.ID] = provideractivation.UnavailableRoute(route, "route_policy", err, commandID, state.RouteGenerations[route.ID])
			}
		}
	}
	readTargets := targets[:0]
	for _, target := range targets {
		if _, failed := excluded[target.RouteInstanceID]; !failed {
			readTargets = append(readTargets, target)
		}
	}
	for _, result := range credentials.ReadActivationMetadataEach(ctx, readTargets) {
		if result.Err == nil {
			metadata = append(metadata, result.Metadata)
			if routeBindingCount(state.Desired.Bindings, result.Target.RouteInstanceID) == 0 {
				if routeGrants[result.Target.RouteInstanceID] == nil {
					routeGrants[result.Target.RouteInstanceID] = map[seam.ExecutionMode]int64{}
				}
				routeGrants[result.Target.RouteInstanceID][result.Target.Mode] = result.Metadata.Target.ExpectedGrantRevision
			}
			continue
		}
		for _, route := range state.Desired.Routes {
			if route.ID == result.Target.RouteInstanceID {
				excluded[route.ID] = provideractivation.UnavailableRoute(route, "credential_metadata", result.Err, commandID, 0)
			}
		}
	}
	active, err := activeRouteModes(state.Desired, state.RouteGenerations)
	if err != nil {
		return provideractivation.ProviderCommand{}, err
	}
	for key := range active {
		if _, failed := excluded[strings.SplitN(key, "\x00", 2)[0]]; failed {
			delete(active, key)
		}
	}
	plans, grants, intents, err := activationPlansIsolated(state.Desired, metadata, commandID, active, excluded)
	if err != nil {
		return provideractivation.ProviderCommand{}, err
	}
	if err = configureCredentialIntent(plans, metadata, requalifyCredential); err != nil {
		return provideractivation.ProviderCommand{}, err
	}
	for bindingID, target := range bindingTargets {
		if _, failed := excluded[target.RouteInstanceID]; failed {
			continue
		}
		item, ok := findMetadata(metadata, target.ReferenceID, target.RouteInstanceID, target.Mode)
		if !ok {
			return provideractivation.ProviderCommand{}, hold("normalized binding metadata is incomplete")
		}
		grants[bindingID] = item.Target.ExpectedGrantRevision
	}
	return provideractivation.ProviderCommand{Config: config.ProviderCommand{
		CommandID: commandID, ExpectedRevision: snapshot.Revision, Source: source, Endpoint: endpoint, Desired: state.Desired.DeepCopy(),
	}, Credentials: plans, GrantRevisions: grants, RouteGrantRevisions: routeGrants, SubjectIntents: intents, Excluded: excluded}, nil
}
