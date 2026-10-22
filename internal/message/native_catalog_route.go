package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) nativeCatalogSnapshotForQuery(ctx context.Context, query seam.NativeCatalogQuery) (seam.NativeCatalogSnapshot, error) {
	if query.RouteModel == (seam.RouteModelIntent{}) {
		if query.ModelBindingID == "" {
			return seam.NativeCatalogSnapshot{}, nativeCatalogError("Choose one native model before preparing tool refresh.")
		}
		return a.nativeCatalogSnapshot(ctx, query.ModelBindingID)
	}
	if query.ModelBindingID != "" || !query.RouteModel.SelectionComplete() || query.RouteModel.ExecutionMode != seam.ExecutionModeNativeAgent ||
		a.runtime == nil || a.readRouteModelChoice == nil {
		return seam.NativeCatalogSnapshot{}, nativeCatalogError("The selected native route and model are unavailable.")
	}
	revision, err := a.acceptanceRevision(ctx)
	if err != nil {
		return seam.NativeCatalogSnapshot{}, err
	}
	choice, _, failure := a.readRouteModelChoice(ctx, revision, query.RouteModel)
	if failure != nil {
		return seam.NativeCatalogSnapshot{}, failure
	}
	if !sameSelectedRouteModel(choice.RouteModelIntent, query.RouteModel) || !choice.ProvenanceValid() {
		return seam.NativeCatalogSnapshot{}, nativeCatalogError("The selected native account, route, payer, or model is no longer available.")
	}
	numeric := choice.ConfigurationRevision
	if numeric == 0 || choice.RouteGeneration <= 0 || choice.CredentialReference == "" {
		return seam.NativeCatalogSnapshot{}, nativeCatalogError("The current native route coordinate is unavailable.")
	}
	lease, err := a.runtime.AcquireRoute(ctx, numeric,
		providerruntime.ResourceKey{RouteInstanceID: choice.RouteInstanceID, Generation: choice.RouteGeneration},
		choice.AccountID, choice.RouteTypeID, choice.CredentialReference)
	if err != nil {
		return seam.NativeCatalogSnapshot{}, err
	}
	defer lease.Release(context.Background())
	resource := lease.Snapshot()
	credential := lease.Credential()
	if resource.Key.RouteInstanceID != choice.RouteInstanceID || resource.Key.Generation != choice.RouteGeneration ||
		resource.AccountID != choice.AccountID || resource.RouteType != choice.RouteTypeID ||
		resource.CredentialReference != choice.CredentialReference || credential == nil ||
		credential.ReferenceID() != choice.CredentialReference || credential.Generation() != resource.CredentialGeneration {
		return seam.NativeCatalogSnapshot{}, nativeCatalogError("The current native route credential could not be matched to its lease.")
	}
	choice = routeModelWithLeasedCredential(choice, resource.CredentialGeneration)
	adapter, err := lease.AdapterForModel(choice.BindingProjection())
	if err != nil || adapter == nil || adapter.BindingID() != "" {
		return seam.NativeCatalogSnapshot{}, nativeCatalogError("The selected native route is unavailable.")
	}
	home, ok := adapter.(seam.NativeHomeProvider)
	if !ok || home.NativeHomeAffinity().Validate() != nil || home.NativeHomeAffinity().AccountID != choice.AccountID {
		return seam.NativeCatalogSnapshot{}, nativeCatalogError("The selected native account home is unavailable.")
	}
	fingerprint, err := hostCatalogFingerprint(copiedHostDefinitions(a.toolRegistry))
	if err != nil {
		return seam.NativeCatalogSnapshot{}, err
	}
	return seam.NativeCatalogSnapshot{ConfigRevision: numeric, Binding: choice.BindingProjection(),
		RouteModel: choice, NativeHome: home.NativeHomeAffinity(), Tools: fingerprint}, nil
}
