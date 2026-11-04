package providerhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/provider/codex"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type routeFactory struct {
	requestCodec anthropic.RequestCodec
	streamCodec  anthropic.StreamCodec
	native       *nativeResourceOwner
	log          *slog.Logger
	definitions  func() []seam.ToolDefinition
	compatRates  *CompatRateHub
}

func newRouteFactory(ctx context.Context, options Options, native *nativeResourceOwner, log *slog.Logger) (*routeFactory, error) {
	factory := &routeFactory{
		requestCodec: options.RequestCodec, streamCodec: options.StreamCodec,
		log: log, definitions: options.ToolDefinitions, native: native,
	}
	return factory, nil
}

func (f *routeFactory) Build(ctx context.Context, prep provideractivation.RoutePreparation) (provideractivation.PreparedRoute, error) {
	if f == nil || ctx == nil || ctx.Err() != nil {
		return provideractivation.PreparedRoute{}, resourceError("route_factory_context_invalid")
	}
	if prep.Route.ID == "" || prep.Route.AccountID == "" ||
		prep.Route.TypeID == "" || prep.Credential.Credential == nil {
		return provideractivation.PreparedRoute{}, resourceError("route_preparation_incomplete")
	}
	if err := providerconfig.RoutePreparationError(prep.Route, providerconfig.DefaultRegistry()); err != nil {
		return provideractivation.PreparedRoute{}, err
	}
	switch prep.Route.TypeID {
	case providerconfig.RouteTypeOpenAICompatHTTP:
		return f.buildCompatHTTP(ctx, prep)
	case providerconfig.RouteTypeGeminiAPIGenerateContent, providerconfig.RouteTypeOpenAIAPIHTTP, providerconfig.RouteTypeOllamaLocalProxy, providerconfig.RouteTypeOllamaSubscriptionCloudHTTP, providerconfig.RouteTypeOllamaSubscriptionLocalRelay:
		return f.buildOrdinaryHTTP(ctx, prep)
	case providerconfig.RouteTypeAnthropicSubscriptionMessages:
		baseURL, err := decodeHTTPBaseURL(prep.Route.TypeID, prep.Route.Settings)
		if err != nil {
			return provideractivation.PreparedRoute{}, f.failure(prep, "anthropic_settings_invalid")
		}
		client, closeTransport, err := newAnthropicClient(baseURL)
		if err != nil {
			return provideractivation.PreparedRoute{}, f.failure(prep, "anthropic_transport_setup_failed")
		}
		adapters := make(map[seam.OpaqueID]seam.ProviderAdapter, len(prep.Bindings))
		for _, binding := range prep.Bindings {
			if binding.RouteInstanceID != seam.OpaqueID(prep.Route.ID) ||
				binding.AccountID != seam.OpaqueID(prep.Route.AccountID) {
				closeTransport()
				return provideractivation.PreparedRoute{}, f.failure(prep, "anthropic_binding_coordinate_mismatch")
			}
			adapters[binding.ModelBindingID] = anthropic.NewAdapter(
				binding.ModelBindingID, client, f.requestCodec, f.streamCodec, f.log,
			)
		}
		return provideractivation.PreparedRoute{
			Adapters:       adapters,
			DiscoverModels: anthropicRouteDiscovery(client, baseURL, seam.APIKeyProviderAnthropicSubscriptionToken),
			AdapterForModel: func(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
				return anthropic.NewAdapter(coordinate.ModelBindingID, client, f.requestCodec, f.streamCodec, f.log), nil
			},
			Close: onceRouteClose(closeTransport),
		}, nil

	case providerconfig.RouteTypeAnthropicAPIMessages:
		baseURL, err := decodeHTTPBaseURL(prep.Route.TypeID, prep.Route.Settings)
		if err != nil {
			return provideractivation.PreparedRoute{}, f.failure(prep, "anthropic_api_settings_invalid")
		}
		client, closeTransport, err := newAnthropicClient(baseURL)
		if err != nil {
			return provideractivation.PreparedRoute{}, f.failure(prep, "anthropic_api_transport_setup_failed")
		}
		adapters := make(map[seam.OpaqueID]seam.ProviderAdapter, len(prep.Bindings))
		for _, binding := range prep.Bindings {
			if binding.RouteInstanceID != seam.OpaqueID(prep.Route.ID) || binding.AccountID != seam.OpaqueID(prep.Route.AccountID) {
				closeTransport()
				return provideractivation.PreparedRoute{}, f.failure(prep, "anthropic_api_binding_coordinate_mismatch")
			}
			adapters[binding.ModelBindingID] = anthropic.NewAdapterAtBase(binding.ModelBindingID, client, baseURL, f.requestCodec, f.streamCodec, f.log)
		}
		return provideractivation.PreparedRoute{Adapters: adapters,
			DiscoverModels: anthropicRouteDiscovery(client, baseURL, seam.APIKeyProviderAnthropic),
			AdapterForModel: func(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
				return anthropic.NewAdapterAtBase(coordinate.ModelBindingID, client, baseURL, f.requestCodec, f.streamCodec, f.log), nil
			},
			Close: onceRouteClose(closeTransport)}, nil

	case providerconfig.RouteTypeOpenAISubscriptionAppServer:
		if f.native == nil {
			return provideractivation.PreparedRoute{}, f.failure(prep, "native_dependencies_missing")
		}
		if prep.NativeHome.Validate() != nil || prep.NativeHome.AccountID != seam.OpaqueID(prep.Route.AccountID) {
			return provideractivation.PreparedRoute{}, f.failure(prep, "codex_native_home_invalid")
		}
		installation, err := decodeProcessInstallation(prep.Route.TypeID, prep.Route.Settings)
		if err != nil {
			return provideractivation.PreparedRoute{}, f.failure(prep, "codex_settings_invalid")
		}
		bundle, err := f.native.ensureInstallation(ctx, installation)
		if err != nil {
			return provideractivation.PreparedRoute{}, f.failureError(prep, err)
		}
		home, err := bundle.homes.Prepare(ctx, prep.NativeHome)
		if err != nil {
			return provideractivation.PreparedRoute{}, f.failure(prep, "codex_home_prepare_failed")
		}
		adapters := make(map[seam.OpaqueID]seam.ProviderAdapter, len(prep.Bindings))
		admission := managedprocess.Admission{AccountID: prep.NativeHome.AccountID, Binding: prep.Credential}
		discoverer, err := codex.NewManagedRouteDiscoverer(seam.OpaqueID(prep.Route.AccountID),
			seam.OpaqueID(prep.Route.ID), prep.Generation, home, bundle.broker, admission)
		if err != nil {
			return provideractivation.PreparedRoute{}, f.failure(prep, "codex_route_discovery_prepare_failed")
		}
		for _, binding := range prep.Bindings {
			if binding.RouteInstanceID != seam.OpaqueID(prep.Route.ID) ||
				binding.AccountID != seam.OpaqueID(prep.Route.AccountID) {
				return provideractivation.PreparedRoute{}, f.failure(prep, "codex_binding_coordinate_mismatch")
			}
			adapter, err := codex.NewManagedWithBroker(binding, home, bundle.broker, admission, f.log)
			if err != nil {
				return provideractivation.PreparedRoute{}, f.failure(prep, "codex_adapter_prepare_failed")
			}
			adapters[binding.ModelBindingID] = adapter
		}
		f.native.rememberRoute(prep.Route.ID, prep.Generation, bundle)
		return provideractivation.PreparedRoute{
			Adapters:       adapters,
			DiscoverModels: discoverer.DiscoverModels,
			AdapterForModel: func(coordinate seam.BindingCoordinate) (seam.ProviderAdapter, error) {
				if coordinate.ModelBindingID != "" {
					return codex.NewManagedWithBroker(coordinate, home, bundle.broker, admission, f.log)
				}
				return codex.NewManagedRouteModelWithBroker(coordinate, home, bundle.broker, admission, f.log)
			},
			Close: func(ctx context.Context) error {
				return bundle.broker.Retire(ctx, seam.OpaqueID(prep.Route.ID), int64(prep.Generation))
			},
		}, nil
	default:
		return provideractivation.PreparedRoute{}, f.failure(prep, "route_type_not_supported")
	}
}

func (f *routeFactory) failure(prep provideractivation.RoutePreparation, cause string) error {
	if f != nil && f.log != nil {
		f.log.Warn("provider route factory unavailable", "effect", "the route is not published and cannot serve requests", "module", "providerhost", "receipt", true, "route_instance_id", prep.Route.ID, "route_type_id", prep.Route.TypeID, "generation", prep.Generation, "config_revision", prep.ConfigRevision, "cause_type", cause)
	}
	return resourceError(cause)
}

func (f *routeFactory) failureError(prep provideractivation.RoutePreparation, err error) error {
	cause := "codex_native_resource_prepare_failed"
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		cause = typed.UnderlyingCause.Type
	}
	if f != nil && f.log != nil {
		f.log.Warn("provider route factory unavailable", "effect", "the route is not published and cannot serve requests", "module", "providerhost", "receipt", true, "route_instance_id", prep.Route.ID, "route_type_id", prep.Route.TypeID, "generation", prep.Generation, "config_revision", prep.ConfigRevision, "cause_type", cause)
	}
	return err
}

type routeTransport struct {
	next http.RoundTripper
	base *url.URL
}

func (t *routeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t == nil || t.next == nil || t.base == nil {
		return nil, resourceError("anthropic_transport_unavailable")
	}
	copyReq := req.Clone(req.Context())
	target := *req.URL
	target.Scheme = t.base.Scheme
	target.Host = t.base.Host
	target.Path = joinURLPath(t.base.Path, req.URL.Path)
	target.RawPath = ""
	target.RawQuery = req.URL.RawQuery
	target.Fragment = ""
	copyReq.URL = &target
	if req.Host != "" {
		copyReq.Host = target.Host
	}
	return t.next.RoundTrip(copyReq)
}

func joinURLPath(base, suffix string) string {
	base = strings.TrimRight(base, "/")
	suffix = "/" + strings.TrimLeft(suffix, "/")
	if base == "" {
		return suffix
	}
	return base + suffix
}

func newAnthropicClient(base string) (*http.Client, func(), error) {
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, nil, resourceError("anthropic_base_url_invalid")
	}
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, nil, resourceError("anthropic_default_transport_unsupported")
	}
	cloned := transport.Clone()
	cloned.Proxy = nil
	wrapper := &routeTransport{next: cloned, base: parsed}
	return &http.Client{Transport: wrapper, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, func() {
		cloned.CloseIdleConnections()
	}, nil
}

type httpSettings struct {
	SchemaVersion      int    `json:"schema_version"`
	BaseURL            string `json:"base_url"`
	ProtocolContractID string `json:"protocol_contract_id,omitempty"`
}
type processSettings = providerconfig.ProcessSettings

func decodeHTTPBaseURL(routeType string, raw json.RawMessage) (string, error) {
	registry := providerconfig.DefaultRegistry()
	descriptor, ok := registry.Lookup(routeType)
	if !ok || descriptor.Settings != providerconfig.SettingsHTTP ||
		descriptor.ValidateSettings(raw) != nil {
		return "", resourceError("anthropic_settings_invalid")
	}
	var settings httpSettings
	if err := decodeStrict(raw, &settings); err != nil || settings.BaseURL == "" {
		return "", resourceError("anthropic_settings_invalid")
	}
	return settings.BaseURL, nil
}

func decodeProcessInstallation(routeType string, raw json.RawMessage) (providerconfig.NativeInstallation, error) {
	registry := providerconfig.DefaultRegistry()
	descriptor, ok := registry.Lookup(routeType)
	if !ok || descriptor.Settings != providerconfig.SettingsProcess ||
		descriptor.ValidateSettings(raw) != nil {
		return providerconfig.NativeInstallation{}, resourceError("codex_settings_invalid")
	}
	var settings processSettings
	if err := decodeStrict(raw, &settings); err != nil {
		return providerconfig.NativeInstallation{}, resourceError("codex_settings_invalid")
	}
	return settings.SelectedInstallation()
}

func decodeStrict(raw []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return resourceError("settings_trailing_data")
	}
	return nil
}

func onceRouteClose(close func()) func(context.Context) error {
	var once sync.Once
	return func(context.Context) error {
		once.Do(close)
		return nil
	}
}
