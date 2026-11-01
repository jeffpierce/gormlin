package contextwindow

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// bindingInventoryLimit reads a legacy model binding's provider-reported
// limit. A zero limit carries the reason it is unavailable; the caller falls
// through the shared resolution order instead of reporting an unmeasured context.
func bindingInventoryLimit(ctx context.Context, inventory Inventory, binding seam.BindingCoordinate,
	a seam.UsageAttribution) (int64, seam.OpaqueID, string) {
	if inventory == nil {
		return 0, "", "model_inventory_unavailable"
	}
	bindingSnapshot, bindingErr := inventory.Read(ctx, binding)
	if bindingErr != nil || !bindingSnapshot.Current || bindingSnapshot.ObservedConfigurationRevision == 0 {
		return 0, "", "selected_binding_not_current"
	}
	// Source-models refresh stores route-scoped inventory even when a
	// historical model binding remains the send target.
	revision := bindingSnapshot.ObservedConfigurationRevision
	routeReader, routeCapable := inventory.(routeInventory)
	if routeCapable && a.CredentialReferenceID != "" {
		snapshot, routeErr := routeReader.ReadRoute(ctx, revision, modeldiscovery.RouteCoordinate{
			AccountID: a.SelectedBinding.AccountID, RouteInstanceID: a.SelectedBinding.RouteInstanceID,
			RouteTypeID: a.SelectedBinding.RouteTypeID, RouteGeneration: a.SelectedBinding.RouteGeneration,
			CredentialReference: a.CredentialReferenceID,
		})
		if routeErr == nil && snapshot.Current && !snapshot.Stale && snapshot.LastSuccess != nil &&
			snapshot.LatestAttempt != nil && snapshot.LastSuccess.ID == snapshot.LatestAttempt.ID &&
			snapshot.LastSuccess.CredentialGeneration == a.CredentialGeneration {
			if limit := modelInputLimit(snapshot.LastSuccess.Models, binding.VendorModelID); limit != nil && *limit > 0 {
				return *limit, snapshot.LastSuccess.ID, ""
			}
		}
	}
	// Older installs retain binding-scoped observations. They remain
	// usable only when the exact route, credential and revision match.
	if bindingSnapshot.Stale || bindingSnapshot.LastSuccess == nil ||
		bindingSnapshot.LatestAttempt == nil || bindingSnapshot.LatestAttempt.ID != bindingSnapshot.LastSuccess.ID ||
		bindingSnapshot.LastSuccess.CredentialGeneration != a.CredentialGeneration ||
		bindingSnapshot.LastSuccess.CredentialReference != a.CredentialReferenceID ||
		bindingSnapshot.LastSuccess.ConfigurationRevision != revision {
		return 0, "", "binding_inventory_stale"
	}
	limit := modelInputLimit(bindingSnapshot.LastSuccess.Models, binding.VendorModelID)
	if limit == nil || *limit <= 0 {
		return 0, "", "model_input_limit_unavailable"
	}
	return *limit, bindingSnapshot.LastSuccess.ID, ""
}
