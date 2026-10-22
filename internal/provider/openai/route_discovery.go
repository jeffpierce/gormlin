package openai

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// NewRouteDiscoverer exposes the same inventory implementation as Adapter,
// with no model binding or dispatch capability in the route resource.
func NewRouteDiscoverer(base string, client *http.Client) (seam.ProviderModelDiscoverer, error) {
	u, err := url.Parse(base)
	if client == nil || err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "api.openai.com") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/" && u.Path != "/v1") {
		return nil, errors.New("openai: invalid discovery route")
	}
	return &Adapter{base: strings.TrimSuffix(strings.TrimRight(base, "/"), "/v1"), client: client}, nil
}
