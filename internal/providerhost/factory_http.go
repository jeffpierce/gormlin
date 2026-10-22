package providerhost

import (
	"context"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/provider/gemini"
	"github.com/jeffpierce/gormlin/internal/provider/ollama"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Each exact route generation owns its transport; no ambient proxy, redirect,
// account client state or adapter-internal endpoint rewriting is shared.
func (f *routeFactory) buildOrdinaryHTTP(ctx context.Context, prep provideractivation.RoutePreparation) (provideractivation.PreparedRoute, error) {
	base, err := decodeHTTPBaseURL(prep.Route.TypeID, prep.Route.Settings)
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
	var discoverer seam.ProviderModelDiscoverer
	if prep.Route.TypeID == providerconfig.RouteTypeGeminiAPIGenerateContent {
		discoverer, err = gemini.NewRouteDiscoverer(base, client)
	} else if prep.Route.TypeID == providerconfig.RouteTypeOpenAIAPIHTTP {
		discoverer, err = openai.NewRouteDiscoverer(base, client)
	} else {
		discoverer, err = ollama.NewRouteDiscoverer(prep.Route.TypeID, base, client)
	}
	if err != nil {
		_ = closeOwned(ctx)
		return provideractivation.PreparedRoute{}, f.failure(prep, "http_route_discovery_invalid")
	}
	owned.DiscoverModels = discoverer.DiscoverModels
	owned.AdapterForModel = func(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
		switch prep.Route.TypeID {
		case providerconfig.RouteTypeGeminiAPIGenerateContent:
			return gemini.NewAdapter(coordinate, base, client, f.definitions, f.log)
		case providerconfig.RouteTypeOpenAIAPIHTTP:
			return openai.NewAdapter(coordinate, base, client, f.definitions, f.log)
		default:
			return ollama.NewAdapter(coordinate, base, client, f.definitions, f.log)
		}
	}
	for _, binding := range prep.Bindings {
		if binding.RouteInstanceID != seam.OpaqueID(prep.Route.ID) || binding.RouteTypeID != seam.OpaqueID(prep.Route.TypeID) ||
			binding.AccountID != seam.OpaqueID(prep.Route.AccountID) || binding.RouteGeneration != prep.Generation || binding.ExecutionMode != seam.ExecutionModeOrdinary {
			_ = closeOwned(ctx)
			return provideractivation.PreparedRoute{}, f.failure(prep, "http_binding_coordinate_mismatch")
		}
		var adapter seam.ProviderAdapter
		if prep.Route.TypeID == providerconfig.RouteTypeGeminiAPIGenerateContent {
			adapter, err = gemini.NewAdapter(binding, base, client, f.definitions, f.log)
		} else if prep.Route.TypeID == providerconfig.RouteTypeOpenAIAPIHTTP {
			adapter, err = openai.NewAdapter(binding, base, client, f.definitions, f.log)
		} else {
			adapter, err = ollama.NewAdapter(binding, base, client, f.definitions, f.log)
		}
		if err != nil {
			_ = closeOwned(ctx)
			return provideractivation.PreparedRoute{}, f.failure(prep, "http_adapter_preparation_failed")
		}
		owned.Adapters[binding.ModelBindingID] = adapter
	}
	return owned, nil
}
