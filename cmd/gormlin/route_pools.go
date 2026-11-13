package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/routecost"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/systemone"
)

// composeRoutePools opens the route-pool store over settings.json. The message
// authority resolves pool choices from it at send, and Admin edits it over the
// bridge; both read the same section, so an edit applies to the next message.
func composeRoutePools(d windowDeps, log *slog.Logger) *routing.Store {
	return routing.NewStore(d.homes.Settings, log)
}

// composeRoutingPools is the saved pools, Auto (which reads the chosen account
// route's model list from the same inventory the picker shows, places it with
// the project lead's tier map and picks by the operator's vendor preference), and the
// decision model on the operator's local Ollama at the one configured Ollama
// URL (MemoryEmbeddingOllamaURL, read at each call).
func composeRoutingPools(d windowDeps, w *windowStartup) *routing.Pools {
	inventory := autoRouteInventory{config: d.configAuthority}
	if w.providers != nil {
		inventory.models = w.providers.ModelDiscovery
	}
	decider := systemone.Config{BaseURL: systemone.DefaultURL, Lifetime: w.ctx, Log: w.log, URL: func(ctx context.Context) string {
		snapshot, err := d.configAuthority.Read(ctx)
		if err != nil {
			return ""
		}
		return snapshot.Config.MemoryEmbeddingOllamaURL
	}}
	if d.flags.testDecisionDigest != "" {
		decider.Digest, decider.DigestSource = d.flags.testDecisionDigest, "launch_flag_test_only"
	}
	store := composeRoutePools(d, w.log)
	vendorOrder := func(ctx context.Context) routing.VendorOrder {
		saved, err := store.SavedVendorOrder(ctx)
		if err != nil {
			w.log.Warn("routing: vendor preference unreadable", "module", "routing", "effect", "Auto picks by the default vendor order", "cause", err.Error())
		}
		return routing.EffectiveVendorOrder(saved, directVendors(ctx, d.configAuthority))
	}
	decision := systemone.New(decider)
	decision.Prime()
	return routing.NewPools(store, routing.NewAutoSource(inventory, vendorOrder, w.log), decision)
}

// routeCostPools is the message authority's pool source with Auto's cost
// source: Auto then takes the cheapest model at or above the decided level
// for each message, by the usage log's prefix and cache state and the
// pricing catalog's rates (internal/routecost).
type routeCostPools struct {
	*routing.Pools
	*routecost.Estimator
}

func withRouteCosts(pools *routing.Pools, usage routecost.UsageReader, quote routecost.Quoter) *routeCostPools {
	return &routeCostPools{Pools: pools, Estimator: routecost.New(usage, quote)}
}

// directVendors is the maker of each configured direct provider account, in
// the order the accounts were added (the provider graph keeps that order).
func directVendors(ctx context.Context, authority *config.Authority) []string {
	snapshot, err := authority.Read(ctx)
	if err != nil || snapshot.Config.Providers == nil {
		return nil
	}
	var out []string
	for _, account := range snapshot.Config.Providers.Desired.Accounts {
		if account.Enabled {
			out = append(out, routing.DirectVendor(account.VendorID))
		}
	}
	return out
}

type autoRouteInventory struct {
	config *config.Authority
	models *modeldiscovery.Authority
}

// AutoRoute qualifies the Auto choice's account, route, credential reference,
// payer and mode against the current configuration (the same check a model
// choice gets), names the maker a direct route serves, then reads the route's
// retained model list. It never contacts a provider: the Chat menu and the
// context meter read it on the drainer every page read shares.
func (r autoRouteInventory) AutoRoute(ctx context.Context, choice seam.RouteModelIntent) (routing.AutoRoute, error) {
	out, _, err := r.heldRoute(ctx, choice)
	return out, err
}

// ListRoute is AutoRoute for a send: with no list retained yet (just after
// start, or a listing still in flight) it joins or starts the same exact route
// listing the model picker runs.
func (r autoRouteInventory) ListRoute(ctx context.Context, choice seam.RouteModelIntent) (routing.AutoRoute, error) {
	out, listing, err := r.heldRoute(ctx, choice)
	if err != nil || out.Listed || listing == nil {
		return out, err
	}
	fresh, err := r.models.RefreshRoute(ctx, listing.revision, listing.coordinate)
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

// routeListing is the exact route listing a send would join.
type routeListing struct {
	revision   uint64
	coordinate modeldiscovery.RouteCoordinate
}

func (r autoRouteInventory) heldRoute(ctx context.Context, choice seam.RouteModelIntent) (routing.AutoRoute, *routeListing, error) {
	if r.config == nil {
		return routing.AutoRoute{}, nil, errors.New("configuration_unavailable")
	}
	snapshot, err := r.config.Read(ctx)
	if err != nil {
		return routing.AutoRoute{}, nil, fmt.Errorf("configuration_read_failed")
	}
	current, err := config.ResolveRouteModelIntent(snapshot, choice)
	if err != nil {
		return routing.AutoRoute{}, nil, errors.New("selected_route_unavailable")
	}
	meta, err := config.RouteModelMetadata(snapshot.Config, current)
	if err != nil {
		return routing.AutoRoute{}, nil, errors.New("account_route_payer_or_mode_changed")
	}
	out := routing.AutoRoute{Route: current, Cause: "model_inventory_unavailable", Vendor: routing.DirectVendor(meta.VendorID)}
	if r.models == nil {
		return out, nil, nil
	}
	coordinate := modeldiscovery.RouteCoordinate{AccountID: current.AccountID, RouteInstanceID: current.RouteInstanceID,
		RouteTypeID: current.RouteTypeID, RouteGeneration: current.RouteGeneration, CredentialReference: current.CredentialReference}
	observed, err := r.models.ReadRoute(ctx, snapshot.Revision, coordinate)
	switch {
	case err != nil:
		out.Cause = "model_inventory_read_failed:" + modeldiscovery.ListingFailureCause(err)
	case observed.LastSuccess != nil:
		out.Listed, out.Cause = true, ""
		out.ObservationID, out.Models = observed.LastSuccess.ID, observed.LastSuccess.Models
		out.Route.CredentialGeneration = observed.LastSuccess.CredentialGeneration
	case observed.Refreshing:
		out.Cause = "model_listing_in_progress"
	default:
		out.Cause = "model_list_not_read"
	}
	return out, &routeListing{revision: snapshot.Revision, coordinate: coordinate}, nil
}
