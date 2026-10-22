package ollama

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// NewRouteDiscoverer retains local/cloud availability checks from Adapter's
// inventory path while carrying no model binding or dispatch target.
func NewRouteDiscoverer(routeType, base string, client *http.Client) (seam.ProviderModelDiscoverer, error) {
	u, err := url.Parse(base)
	if client == nil || err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return nil, fail("invalid_endpoint")
	}
	local, relay := false, false
	ip := net.ParseIP(u.Hostname())
	loopback := strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
	switch routeType {
	case localRoute:
		local = true
		if (u.Scheme != "http" && u.Scheme != "https") || !loopback {
			return nil, fail("local_endpoint_not_loopback")
		}
	case cloudRoute:
		if u.Scheme != "https" || u.Host != "ollama.com" {
			return nil, fail("cloud_endpoint_not_direct")
		}
	case relayRoute:
		relay = true
		if u.Scheme != "http" || !loopback {
			return nil, fail("relay_endpoint_not_loopback_http")
		}
	default:
		return nil, fail("unsupported_route_type")
	}
	// The process logger (slog.SetDefault at boot): discovery logs a model
	// whose facts could not be read, so the discoverer must have one.
	log := slog.Default().With("module", "provider.ollama")
	return &Adapter{base: strings.TrimRight(base, "/"), client: client, local: local, relay: relay, log: log}, nil
}
