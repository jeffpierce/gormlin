package provideractivation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) reuseProviderRoute(ctx context.Context, p *providerPreparation, route providerconfig.Route,
	coordinates []seam.BindingCoordinate, projection config.ProviderProjection) (providerruntime.RouteResource, []providerruntime.PreparedBinding, error) {
	var empty providerruntime.RouteResource
	if _, _, err := providerconfig.EffectiveRoutePolicy(route, p.next.Config.Providers.Desired.Bindings); err != nil {
		return empty, nil, stageFailure("route_policy", failure("route_policy_unresolved"))
	}
	credential := p.byReference[route.CredentialID]
	if credential == nil {
		return empty, nil, &routeReferenceFailure{route.CredentialID, stageFailure("credential_observe", failure("route_credential_missing"))}
	}
	view, err := credential.BindingView()
	if err != nil {
		return empty, nil, &routeReferenceFailure{route.CredentialID, stageFailure("credential_observe", err)}
	}
	if err := checkRouteCredentialView(route, view); err != nil {
		return empty, nil, &routeReferenceFailure{route.CredentialID, stageFailure("credential_observe", err)}
	}

	key := providerruntime.ResourceKey{RouteInstanceID: seam.OpaqueID(route.ID), Generation: p.next.Config.Providers.RouteGenerations[route.ID]}
	lease, err := a.runtime.AcquireActiveRoute(ctx, p.prior.Revision, key, seam.OpaqueID(route.AccountID),
		seam.OpaqueID(route.TypeID), seam.CredentialReferenceID(route.CredentialID))
	if err != nil {
		return empty, nil, stageFailure("route_resource_reuse", err)
	}
	defer lease.Release(ctx)

	active := lease.Snapshot()
	if active.CredentialReference != view.CredentialReference || active.CredentialGeneration != view.CredentialGeneration ||
		lease.Credential() == nil || lease.Credential().AuthClass() != view.ExpectedAuthClass ||
		!sameExpiry(active.CredentialExpiresAt, view.CredentialExpiresAt) {
		return empty, nil, &routeReferenceFailure{route.CredentialID,
			stageFailure("credential_observe", failure("route_credential_generation_changed"))}
	}

	nativeHome, err := deriveNativeHome(route, coordinates, view)
	if err != nil {
		return empty, nil, stageFailure("native_resources", err)
	}
	rows := make([]providerruntime.PreparedBinding, 0, len(coordinates))
	for _, coordinate := range coordinates {
		if err := ctx.Err(); err != nil {
			return empty, nil, err
		}
		adapter, err := lease.AdapterForModel(coordinate)
		if err != nil {
			return empty, nil, stageFailure("adapter_set", err)
		}
		if !adapterNativeHomeMatches(adapter, nativeHome) {
			return empty, nil, stageFailure("adapter_set", failure("route_native_home_mismatch"))
		}
		rows = append(rows, preparedBindingFromView(coordinate, nativeHome, projection.Metadata[coordinate.ModelBindingID], view, adapter))
	}
	return providerruntime.RouteResource{Key: key, AccountID: seam.OpaqueID(route.AccountID), RouteType: seam.OpaqueID(route.TypeID)}, rows, nil
}

func preparedBindingFromView(coordinate seam.BindingCoordinate, nativeHome seam.NativeHomeAffinity, metadata seam.UsageBindingMetadata,
	view credentialauthority.PreparedBindingView, adapter seam.ProviderAdapter) providerruntime.PreparedBinding {
	return providerruntime.PreparedBinding{
		Binding: coordinate, NativeHome: nativeHome, Metadata: metadata,
		CredentialReference: view.CredentialReference, CredentialGeneration: view.CredentialGeneration,
		PinID: view.PinID, PinRevision: view.PinRevision, ExpectedAuthClass: view.ExpectedAuthClass,
		Credential: view.Credential, CredentialExpiresAt: view.CredentialExpiresAt, Adapter: adapter,
	}
}
