package providerhost

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"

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
	classes   *compatClassLog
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
	d.classes.observe(d.settings, list.Models, true, "listing_read")
	return list, nil
}

// compatClassLog logs at INFO the class requests to one route generation
// carry (providerconfig.CompatRequestClass) when it is first decided, when a
// listing first settles it, and whenever it changes; requests resolve it the
// same way from the same listing and log it at DEBUG.
type compatClassLog struct {
	mu                            sync.Mutex
	log                           *slog.Logger
	accountID, routeID, laneClass string
	last                          *providerconfig.CompatClassDecision
}

func (l *compatClassLog) observe(settings providerconfig.CompatSettings, models []seam.ProviderModel, read bool, trigger string) {
	if l == nil || l.log == nil {
		return
	}
	d := providerconfig.CompatRequestClass(l.laneClass, settings, providerconfig.CompatAccountListing(settings, models, read))
	l.mu.Lock()
	previous := l.last
	decided := previous == nil || (previous.Listing == providerconfig.CompatListingNotRead && d.Listing != previous.Listing)
	changed := previous != nil && previous.Class != d.Class
	l.last = &d
	l.mu.Unlock()
	attrs := append([]any{"module", "providerhost", "account_id", l.accountID, "route_instance_id", l.routeID, "trigger", trigger}, d.LogAttrs()...)
	switch {
	case changed:
		l.log.Info("openai-compat route request class changed", append(attrs, "previous_class", previous.Class, "previous_listing", previous.Listing)...)
	case decided:
		l.log.Info("openai-compat route request class decided", attrs...)
	default:
		l.log.Debug("openai-compat route request class unchanged", attrs...)
	}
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
	// The route type's billing class is its lane's (providerconfig validation).
	laneClass := providerconfig.BillingMeteredAPI
	if descriptor, known := providerconfig.DefaultRegistry().Lookup(prep.Route.TypeID); known {
		laneClass = descriptor.IntendedBillingClass
	}
	classes := &compatClassLog{log: f.log, accountID: prep.Route.AccountID, routeID: prep.Route.ID, laneClass: laneClass}
	owned.DiscoverModels = compatDiscoverer{accountID: prep.Route.AccountID, settings: settings, client: client, rates: f.compatRates, classes: classes, log: f.log}.DiscoverModels
	owned.AdapterForModel = func(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
		return openaicompat.NewAdapter(coordinate, settings, client, f.definitions, f.log)
	}
	f.log.Info("openai-compat route prepared", "module", "providerhost", "account_id", prep.Route.AccountID,
		"route_instance_id", prep.Route.ID, "generation", prep.Generation, "display_name", settings.DisplayName,
		"host_kind", settings.HostKind, "price_source", settings.PriceSource)
	classes.observe(settings, nil, false, "route_prepared")
	warnCompatPriceMissing(f.log, prep.Route.AccountID, prep.Route.ID, settings)
	// A price the settings state is in pricing from the moment the route is
	// prepared (at start, and on every settings change), with no listing read.
	if source, models, published := f.compatRates.publishSettled(prep.Route.AccountID, settings); published {
		f.log.Info("openai-compat account rates published at route preparation", "module", "providerhost", "account_id", prep.Route.AccountID,
			"route_instance_id", prep.Route.ID, "generation", prep.Generation, "price_source", settings.PriceSource, "rate_source", source, "models", models)
	}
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
