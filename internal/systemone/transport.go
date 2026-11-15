package systemone

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
)

var (
	errDestination     = errors.New("local_ollama_destination_refused")
	errRedirectLimit   = errors.New("local_ollama_redirect_limit")
	errLocalResolution = errors.New("local_ollama_name_resolution_failed")
)

type endpointTransport struct {
	endpoint *url.URL
	base     *http.Transport
}

func localTransport(endpoint *url.URL) *endpointTransport {
	t := &endpointTransport{endpoint: endpoint}
	t.base = &http.Transport{Proxy: nil, DialContext: t.dial, MaxIdleConns: 4, IdleConnTimeout: 90 * time.Second}
	return t
}
func endpointPort(u *url.URL) string {
	if u.Port() != "" {
		return u.Port()
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}
func (t *endpointTransport) check(u *url.URL) error {
	if u == nil || u.Opaque != "" || !strings.EqualFold(u.Scheme, t.endpoint.Scheme) ||
		!strings.EqualFold(u.Hostname(), t.endpoint.Hostname()) || endpointPort(u) != endpointPort(t.endpoint) {
		return errDestination
	}
	return nil
}
func (t *endpointTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.check(req.URL); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}
func (t *endpointTransport) redirect(req *http.Request, via []*http.Request) error {
	if err := t.check(req.URL); err != nil {
		return err
	}
	if len(via) >= 10 {
		return errRedirectLimit
	}
	return nil
}

// Resolve localhost once, validate each address, and dial the literal checked
// address. No proxy or second hostname lookup can move the body off-machine.
func (t *endpointTransport) dial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || !strings.EqualFold(host, t.endpoint.Hostname()) || port != endpointPort(t.endpoint) {
		return nil, errDestination
	}
	var ips []net.IPAddr
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IPAddr{{IP: ip}}
	} else if strings.EqualFold(host, "localhost") {
		ips, err = net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, errLocalResolution
		}
	} else {
		return nil, errDestination
	}
	var last error
	for _, ip := range ips {
		if !ip.IP.IsLoopback() {
			return nil, errDestination
		}
	}
	for _, ip := range ips {
		dialer := net.Dialer{Timeout: statusTimeout}
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		last = dialErr
	}
	if last == nil {
		return nil, errDestination
	}
	return nil, last
}

func destinationFailure(err error) *routing.DecideError {
	if errors.Is(err, errDestination) {
		return &routing.DecideError{Cause: routing.DeciderOriginRefused, Message: "Auto refused a request outside its captured local Ollama endpoint; no request was sent to that destination."}
	}
	return nil
}
