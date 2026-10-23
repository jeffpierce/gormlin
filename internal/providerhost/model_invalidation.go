package providerhost

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// countAccountModels reads retained route inventories without contacting a
// provider. The desired graph decides whether those rows are selectable.
func (r *Resources) countAccountModels(ctx context.Context, snapshot config.Snapshot, desired providerconfig.Desired, accountID string) (int, bool, string) {
	if r == nil || r.ModelDiscovery == nil || snapshot.Config.Providers == nil {
		return 0, false, "model_inventory_unavailable"
	}
	enabledAccount := false
	for _, account := range desired.Accounts {
		if account.ID == accountID {
			enabledAccount = account.Enabled
			break
		}
	}
	if !enabledAccount {
		return 0, true, ""
	}
	total, complete, incompleteCause := 0, true, ""
	for _, route := range desired.Routes {
		if route.AccountID != accountID || !route.Enabled {
			continue
		}
		generation := snapshot.Config.Providers.RouteGenerations[route.ID]
		if generation < 1 {
			complete = false
			incompleteCause = "route_generation_missing"
			continue
		}
		inventory, err := r.ModelDiscovery.ReadRoute(ctx, snapshot.Revision, modeldiscovery.RouteCoordinate{
			AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.ID),
			RouteTypeID: seam.OpaqueID(route.TypeID), RouteGeneration: generation,
			CredentialReference: seam.CredentialReferenceID(route.CredentialID),
		})
		if err != nil {
			complete = false
			incompleteCause = "inventory_read_failed"
			continue
		}
		if inventory.LastSuccess == nil {
			complete = false
			incompleteCause = "inventory_not_observed"
			continue
		}
		total += len(inventory.LastSuccess.Models)
	}
	if complete {
		return total, true, ""
	}
	return total, false, incompleteCause
}

func (a *AccountAdmin) logModelInvalidation(ctx context.Context, request seam.ProviderAccountUpdate, plan accountUpdatePlan, revision uint64) {
	if plan.modelChangeCause == "" {
		return
	}
	a.log.InfoContext(ctx, "provider.models.invalidated", "module", string(seam.ModuleModelDiscovery),
		"operation_id", string(request.CommandID), "cause", plan.modelChangeCause, "account_id", request.AccountID,
		"route_count", len(plan.routes), "models_removed", plan.modelsRemoved, "models_added", plan.modelsAdded,
		"config_revision", revision, "inventory_count_complete", plan.modelCountComplete,
		"inventory_count_cause", plan.modelCountCause)
}
