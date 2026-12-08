package mcpclient

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
)

const originRefusedCause = "endpoint_origin_refused: configure the intended MCP server URL explicitly; redirects and SSE message endpoints must keep its scheme, host and port"

var errEndpointOrigin = errors.New(originRefusedCause)

// The configured endpoint authorizes an origin, not destinations advertised by
// that server. Apply this even without headers: MCP bodies and session IDs also
// belong to that server. Paths and queries may change within the origin.
type httpOriginBoundary struct {
	endpoint *url.URL
	log      *slog.Logger
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

func (b *httpOriginBoundary) check(request *http.Request) error {
	u := request.URL
	if u != nil && u.Opaque == "" && u.Hostname() != "" &&
		strings.EqualFold(u.Scheme, b.endpoint.Scheme) &&
		strings.EqualFold(u.Hostname(), b.endpoint.Hostname()) &&
		effectivePort(u) == effectivePort(b.endpoint) {
		return nil
	}
	if b.log != nil {
		// Never include either URL: userinfo, path and query may hold secrets.
		b.log.Warn("mcp client endpoint refused", "module", "mcp.client",
			"decision_point", "http_destination", "cause", originRefusedCause,
			"effect", "request not sent to alternate origin", "receipt", true)
	}
	return errEndpointOrigin
}

func (b *httpOriginBoundary) redirect(request *http.Request, via []*http.Request) error {
	if isSingleApprovedSend(request.Context()) {
		return http.ErrUseLastResponse
	}
	if err := b.check(request); err != nil {
		return err
	}
	// Supplying CheckRedirect replaces net/http's default, so retain its bound.
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

func originRefused(err error) bool {
	return err != nil && (errors.Is(err, errEndpointOrigin) || strings.Contains(err.Error(), originRefusedCause))
}
