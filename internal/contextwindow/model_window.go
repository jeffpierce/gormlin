package contextwindow

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type routeInventory interface {
	ReadRoute(context.Context, uint64, modeldiscovery.RouteCoordinate) (modeldiscovery.RouteSnapshot, error)
}

// ObserveModelWindow retains the successful receipt actually read at admission.
// A picker observation may have refreshed without changing the accepted model.
func ObserveModelWindow(ctx context.Context, inventory Inventory, choice seam.RouteModelCoordinate) (*seam.UsageModelWindow, string) {
	if !choice.Complete() || choice.ExplicitUnverified {
		return nil, "selected_route_model_unverified"
	}
	return lastSuccessfulModelWindow(ctx, inventory, choice.RouteModelIntent)
}

func lastSuccessfulModelWindow(ctx context.Context, inventory Inventory, choice seam.RouteModelIntent) (*seam.UsageModelWindow, string) {
	reader, ok := inventory.(routeInventory)
	if !ok {
		return nil, "route_inventory_unavailable"
	}
	snapshot, err := reader.ReadRoute(ctx, choice.ConfigurationRevision, modeldiscovery.RouteCoordinate{
		AccountID: choice.AccountID, RouteInstanceID: choice.RouteInstanceID,
		RouteTypeID: choice.RouteTypeID, RouteGeneration: choice.RouteGeneration,
		CredentialReference: choice.CredentialReference,
	})
	// A newer refresh can be running or failed without revoking this successful
	// capability observation. Current still qualifies the exact route lease;
	// credential identity is checked independently of listing freshness.
	if err != nil || !snapshot.Current || snapshot.LastSuccess == nil ||
		snapshot.LastSuccess.ID == "" || snapshot.LastSuccess.Outcome != modeldiscovery.Success ||
		snapshot.LastSuccess.FinishedAt == nil || snapshot.LastSuccess.FinishedAt.IsZero() ||
		snapshot.LastSuccess.CredentialGeneration != choice.CredentialGeneration {
		return nil, "route_inventory_stale"
	}
	limit := modelInputLimit(snapshot.LastSuccess.Models, choice.VendorModelID)
	if limit == nil || *limit <= 0 {
		return nil, "model_input_limit_unavailable"
	}
	return &seam.UsageModelWindow{ObservationID: snapshot.LastSuccess.ID,
		VendorModelID: choice.VendorModelID, InputTokenLimit: *limit,
		ObservedAt: snapshot.LastSuccess.FinishedAt}, ""
}
