package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// composeRoutePools opens the route-pool store over settings.json. The message
// authority resolves pool choices from it at send, and Admin edits it over the
// bridge; both read the same section, so an edit applies to the next message.
func composeRoutePools(d windowDeps, log *slog.Logger) *routing.Store {
	return routing.NewStore(d.homes.Settings, log)
}

// composeRoutingPools is the saved pools plus Auto, which reads the chosen
// account route's model list from the same model inventory the picker shows.
func composeRoutingPools(d windowDeps, w *windowStartup) *routing.Pools {
	inventory := autoRouteInventory{config: d.configAuthority}
	if w.providers != nil {
		inventory.models = w.providers.ModelDiscovery
	}
	return routing.NewPools(composeRoutePools(d, w.log), routing.NewAutoSource(inventory, w.log))
}

type autoRouteInventory struct {
	config *config.Authority
	models *modeldiscovery.Authority
}

// AutoRoute qualifies the Auto choice's account, route, credential reference,
// payer and mode against the current configuration (the same check a model
// choice gets), then reads the route's retained model list.
func (r autoRouteInventory) AutoRoute(ctx context.Context, choice seam.RouteModelIntent) (routing.AutoRoute, error) {
	if r.config == nil {
		return routing.AutoRoute{}, errors.New("configuration_unavailable")
	}
	snapshot, err := r.config.Read(ctx)
	if err != nil {
		return routing.AutoRoute{}, fmt.Errorf("configuration_read_failed")
	}
	current, err := config.ResolveRouteModelIntent(snapshot, choice)
	if err != nil {
		return routing.AutoRoute{}, errors.New("selected_route_unavailable")
	}
	if _, err = config.RouteModelMetadata(snapshot.Config, current); err != nil {
		return routing.AutoRoute{}, errors.New("account_route_payer_or_mode_changed")
	}
	out := routing.AutoRoute{Route: current, Cause: "model_inventory_unavailable"}
	if r.models == nil {
		return out, nil
	}
	coordinate := modeldiscovery.RouteCoordinate{AccountID: current.AccountID, RouteInstanceID: current.RouteInstanceID,
		RouteTypeID: current.RouteTypeID, RouteGeneration: current.RouteGeneration, CredentialReference: current.CredentialReference}
	if observed, err := r.models.ReadRoute(ctx, snapshot.Revision, coordinate); err == nil && observed.LastSuccess != nil {
		out.Listed, out.Cause = true, ""
		out.ObservationID, out.Models = observed.LastSuccess.ID, observed.LastSuccess.Models
		out.Route.CredentialGeneration = observed.LastSuccess.CredentialGeneration
		return out, nil
	}
	// No list retained yet (just after start, or a listing still in flight):
	// join or start the same exact route listing the model picker runs.
	fresh, err := r.models.RefreshRoute(ctx, snapshot.Revision, coordinate)
	switch {
	case err != nil:
		out.Cause = "model_listing_failed:" + modeldiscovery.ListingFailureCause(err)
	case fresh.Outcome != modeldiscovery.Success:
		out.Cause = "model_listing_" + string(fresh.Outcome) + ":" + fresh.Cause
	default:
		out.Listed, out.Cause = true, ""
		out.ObservationID, out.Models = fresh.ID, fresh.Models
		out.Route.CredentialGeneration = fresh.CredentialGeneration
	}
	return out, nil
}
