package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/provider/compatinfo"
	"github.com/jeffpierce/gormlin/internal/provider/openaicompat"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// compatDiscoverer lists the exact account's models from its own base URL.
type compatDiscoverer struct {
	accountID string
	settings  providerconfig.CompatSettings
	client    *http.Client
	rates     *CompatRateHub
	log       *slog.Logger
}

func (d compatDiscoverer) DiscoverModels(ctx context.Context, credential seam.CredentialHandle) (seam.ProviderModelList, error) {
	cred, ok := credential.(seam.HTTPCredentialHandle)
	if !ok || cred == nil {
		return seam.ProviderModelList{}, errors.New("openai-compat: HTTP credential required")
	}
	list, err := compatinfo.ListModels(ctx, d.client, d.settings, cred)
	if err != nil {
		return list, err
	}
	source, priced := d.rates.publish(d.accountID, d.settings, list.Models)
	d.log.Info("openai-compat models listed", "module", "providerhost", "account_id", d.accountID, "display_name", d.settings.DisplayName,
		"host_kind", d.settings.HostKind, "model_count", len(list.Models), "price_source", d.settings.PriceSource,
		"rate_source", source, "priced_models", priced, "unpriced_models", len(list.Models)-priced)
	return list, nil
}

// buildCompatHTTP prepares one RT-OPENAI-COMPAT-HTTP route generation. Like
// every ordinary HTTP route it owns its transport: no ambient proxy and no
// followed redirect, so a key can only reach the host the account names.
func (f *routeFactory) buildCompatHTTP(ctx context.Context, prep provideractivation.RoutePreparation) (provideractivation.PreparedRoute, error) {
	settings, err := providerconfig.DecodeCompatSettings(prep.Route.Settings)
	if err != nil {
		return provideractivation.PreparedRoute{}, f.failure(prep, "http_route_settings_invalid")
	}
	standard, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return provideractivation.PreparedRoute{}, f.failure(prep, "http_transport_unavailable")
	}
	transport := standard.Clone()
	transport.Proxy = nil
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	closeOwned := onceRouteClose(transport.CloseIdleConnections)
	owned := provideractivation.PreparedRoute{Adapters: make(map[seam.OpaqueID]seam.ProviderAdapter), Close: closeOwned}
	owned.DiscoverModels = compatDiscoverer{accountID: prep.Route.AccountID, settings: settings, client: client, rates: f.compatRates, log: f.log}.DiscoverModels
	owned.AdapterForModel = func(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
		return openaicompat.NewAdapter(coordinate, settings, client, f.definitions, f.log)
	}
	f.log.Info("openai-compat route prepared", "module", "providerhost", "account_id", prep.Route.AccountID,
		"route_instance_id", prep.Route.ID, "generation", prep.Generation, "display_name", settings.DisplayName,
		"host_kind", settings.HostKind, "price_source", settings.PriceSource)
	for _, binding := range prep.Bindings {
		if binding.RouteInstanceID != seam.OpaqueID(prep.Route.ID) || binding.RouteTypeID != seam.OpaqueID(prep.Route.TypeID) ||
			binding.AccountID != seam.OpaqueID(prep.Route.AccountID) || binding.RouteGeneration != prep.Generation || binding.ExecutionMode != seam.ExecutionModeOrdinary {
			_ = closeOwned(ctx)
			return provideractivation.PreparedRoute{}, f.failure(prep, "http_binding_coordinate_mismatch")
		}
		adapter, err := openaicompat.NewAdapter(binding, settings, client, f.definitions, f.log)
		if err != nil {
			_ = closeOwned(ctx)
			return provideractivation.PreparedRoute{}, f.failure(prep, "http_adapter_preparation_failed")
		}
		owned.Adapters[binding.ModelBindingID] = adapter
	}
	return owned, nil
}
