package gemini

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// NewRouteDiscoverer shares Adapter's bounded, paginated inventory without
// constructing a model binding or a dispatch target.
func NewRouteDiscoverer(base string, client *http.Client) (seam.ProviderModelDiscoverer, error) {
	u, err := url.Parse(base)
	if client == nil || err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") || !strings.EqualFold(u.Scheme, "https") ||
		!strings.EqualFold(u.Host, "generativelanguage.googleapis.com") {
		return nil, fail("invalid_endpoint")
	}
	return &Adapter{base: strings.TrimRight(base, "/"), client: client}, nil
}
