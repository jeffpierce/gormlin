package providerhost

import (
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

func compatibleRouteEndpoint(route providerconfig.Route) string {
	settings, err := providerconfig.DecodeCompatSettings(route.Settings)
	if err != nil {
		return ""
	}
	return settings.BaseURL
}

// Compatible servers have independent payer namespaces, including separately
// configured API roots on the same host. Unknown endpoints establish no match.
func compatibleEndpointIdentity(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	u.Host = host
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	u.Fragment = ""
	return u.String()
}

func compatibleEndpointHolders(snapshot config.Snapshot, holders map[string]sourceHolder, base string) map[string]sourceHolder {
	out := map[string]sourceHolder{}
	identity := compatibleEndpointIdentity(base)
	if identity == "" || snapshot.Config.Providers == nil {
		return out
	}
	desired := snapshot.Config.Providers.Desired
	for _, route := range desired.Routes {
		if route.TypeID != providerconfig.RouteTypeOpenAICompatHTTP || compatibleEndpointIdentity(compatibleRouteEndpoint(route)) != identity {
			continue
		}
		for _, ref := range desired.Credentials {
			if ref.ID == route.CredentialID {
				if holder, ok := holders[ref.SourceID]; ok {
					out[ref.SourceID] = holder
				}
			}
		}
	}
	return out
}
