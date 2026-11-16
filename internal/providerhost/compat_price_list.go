package providerhost

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CompatPriceListTimeout bounds one read of a host's price list, so neither a
// price change nor a request waiting on its price is held by a slow host.
const CompatPriceListTimeout = 15 * time.Second

// Outcomes of ReadCompatPriceList. A failed read is CompatPriceListNotRead
// followed by ":" and the listing's cause.
const (
	CompatPriceListRead        = "price_list_read"
	CompatPriceListNotRead     = "price_list_not_read"
	CompatPriceListNone        = "no_price_list"
	CompatPriceListUnavailable = "price_list_reader_unavailable"
)

// ReadCompatPriceList reads an OpenAI-compatible account's model listing on
// its route's current generation when the account's prices come from that
// listing (providerconfig.CompatListingStatesPrices). The route's discoverer
// publishes the listed prices to pricing. Nothing else keeps them: model
// listings and pricing are held in memory, so after a restart a host price
// list is known again only once it is read. An account whose settings state
// its price (a typed price, or none) has no list to read. The caller bounds
// the read; it names what happened and never the URL.
func (r *Resources) ReadCompatPriceList(ctx context.Context, accountID string) string {
	if r == nil || r.config == nil || r.ModelDiscovery == nil {
		return CompatPriceListUnavailable
	}
	snapshot, err := r.config.Read(ctx)
	if err != nil || snapshot.Config.Providers == nil {
		return CompatPriceListUnavailable
	}
	state := snapshot.Config.Providers
	for _, route := range state.Desired.Routes {
		if route.AccountID != accountID || route.TypeID != providerconfig.RouteTypeOpenAICompatHTTP || !route.Enabled {
			continue
		}
		settings, err := providerconfig.DecodeCompatSettings(route.Settings)
		if err != nil || !providerconfig.CompatListingStatesPrices(settings) {
			return CompatPriceListNone
		}
		started := time.Now()
		observed, err := r.ModelDiscovery.RefreshRoute(ctx, snapshot.Revision, modeldiscovery.RouteCoordinate{AccountID: seam.OpaqueID(route.AccountID),
			RouteInstanceID: seam.OpaqueID(route.ID), RouteTypeID: seam.OpaqueID(route.TypeID), RouteGeneration: state.RouteGenerations[route.ID],
			CredentialReference: seam.CredentialReferenceID(route.CredentialID)})
		if err != nil {
			cause := causeToken(modeldiscovery.ListingFailureCause(err))
			r.log.Warn("openai-compat price list not read", "module", "providerhost", "account_id", accountID, "route_instance_id", route.ID,
				"effect", "its models have no price until the host's price list is read; a money ceiling holds its requests meanwhile",
				"cause", cause, "elapsed_ms", time.Since(started).Milliseconds())
			return CompatPriceListNotRead + ":" + cause
		}
		r.log.Info("openai-compat price list read", "module", "providerhost", "account_id", accountID, "route_instance_id", route.ID,
			"model_count", observed.ModelCount, "elapsed_ms", time.Since(started).Milliseconds())
		return CompatPriceListRead
	}
	return CompatPriceListNone
}
