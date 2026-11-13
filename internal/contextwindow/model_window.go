package contextwindow

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type routeInventory interface {
	ReadRoute(context.Context, uint64, modeldiscovery.RouteCoordinate) (modeldiscovery.RouteSnapshot, error)
}

type activeGenerationInventory interface {
	ReadRouteAtActiveGeneration(context.Context, uint64, modeldiscovery.RouteCoordinate, int64) (modeldiscovery.RouteSnapshot, bool, error)
}

// ObserveModelWindow retains the successful receipt actually read at admission.
// A picker observation may have refreshed without changing the accepted model.
func ObserveModelWindow(ctx context.Context, inventory Inventory, choice seam.RouteModelCoordinate) (*seam.UsageModelWindow, string) {
	return selectedModelWindow(ctx, inventory, choice.RouteModelIntent)
}

// selectedModelWindow is the one rule for reading a selection's listed limit,
// shared by admission, the meter and the cross-model estimate. A model ID the
// list never confirmed (explicit unverified), or a choice without the
// generations the host captures at send, has no listing to read: the shared
// order then supplies the window and names selected_route_model_unverified.
func selectedModelWindow(ctx context.Context, inventory Inventory, choice seam.RouteModelIntent) (*seam.UsageModelWindow, string) {
	if !choice.Complete() || choice.ExplicitUnverified {
		return nil, "selected_route_model_unverified"
	}
	return lastSuccessfulModelWindow(ctx, inventory, choice)
}

func lastSuccessfulModelWindow(ctx context.Context, inventory Inventory, choice seam.RouteModelIntent) (*seam.UsageModelWindow, string) {
	reader, ok := inventory.(routeInventory)
	if !ok {
		return nil, "route_inventory_unavailable"
	}
	coordinate := modeldiscovery.RouteCoordinate{
		AccountID: choice.AccountID, RouteInstanceID: choice.RouteInstanceID,
		RouteTypeID: choice.RouteTypeID, RouteGeneration: choice.RouteGeneration,
		CredentialReference: choice.CredentialReference,
	}
	snapshot, err := reader.ReadRoute(ctx, choice.ConfigurationRevision, coordinate)
	if (err != nil || !snapshot.Current) && choice.CredentialGeneration > 0 {
		// The choice may be pinned to a generation an unrelated settings edit
		// retired. Same route instance + same credential
		// generation is the same capability; read it at the active generation.
		if active, ok := inventory.(activeGenerationInventory); ok {
			if moved, found, movedErr := active.ReadRouteAtActiveGeneration(ctx, choice.ConfigurationRevision,
				coordinate, choice.CredentialGeneration); found {
				snapshot, err = moved, movedErr
			}
		}
	}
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
