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
	"github.com/jeffpierce/gormlin/internal/systemone"
)

// composeRoutePools opens the route-pool store over settings.json. The message
// authority resolves pool choices from it at send, and Admin edits it over the
// bridge; both read the same section, so an edit applies to the next message.
func composeRoutePools(d windowDeps, log *slog.Logger) *routing.Store {
	return routing.NewStore(d.homes.Settings, log)
}

// composeRoutingPools is the saved pools, Auto (which reads the chosen account
// route's model list from the same inventory the picker shows, and its prices
// from pricing), and the decision model on the operator's local Ollama at the
// one configured Ollama URL (MemoryEmbeddingOllamaURL, read at each call).
func composeRoutingPools(d windowDeps, w *windowStartup, prices *pricingHost) *routing.Pools {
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
	var reader routing.PriceReader
	if prices != nil {
		reader = autoPrices{prices}
	}
	return routing.NewPools(composeRoutePools(d, w.log), routing.NewAutoSource(inventory, reader, w.log), systemone.New(decider))
}

// autoPrices reads Auto's ranking price from the one pricing store.
type autoPrices struct{ prices *pricingHost }

func (p autoPrices) ModelPrice(ctx context.Context, vendor, modelID string) routing.ModelPrice {
	price := p.prices.ListPrice(ctx, vendor, modelID)
	return routing.ModelPrice{InputPerMillion: price.InputPerMillion, OutputPerMillion: price.OutputPerMillion,
		SnapshotID: string(price.SnapshotID), Reason: price.Reason}
}

type autoRouteInventory struct {
	config *config.Authority
	models *modeldiscovery.Authority
}

// AutoRoute qualifies the Auto choice's account, route, credential reference,
// payer and mode against the current configuration (the same check a model
// choice gets), names the route's pricing source, then reads the route's
// retained model list.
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
	meta, err := config.RouteModelMetadata(snapshot.Config, current)
	if err != nil {
		return routing.AutoRoute{}, errors.New("account_route_payer_or_mode_changed")
	}
	out := routing.AutoRoute{Route: current, Cause: "model_inventory_unavailable"}
	if vendor, ok := seam.PricingSourceVendorID(meta.VendorID); ok {
		out.PricingVendor = vendor
		if meta.VendorID == seam.ProviderVendorOpenAICompat {
			out.PricingVendor = seam.PricingVendorForCompatAccount(string(current.AccountID))
		}
	}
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
