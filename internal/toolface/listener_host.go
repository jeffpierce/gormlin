package toolface

import (
	"net"
	"net/http"
)

// A wildcard listener accepts only the literal destination of this connection,
// at its bound port. Never resolve an attacker-supplied Host or admit DNS names.
// LocalAddrContextKey is populated by net/http, not request headers.
func faceHostAllowed(bound string, r *http.Request) bool {
	host, port, err := net.SplitHostPort(bound)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsUnspecified() {
		return r.Host == bound
	}
	requested, requestedPort, err := net.SplitHostPort(r.Host)
	if err != nil || requestedPort != port {
		return false
	}
	requestedIP := net.ParseIP(requested)
	if requestedIP == nil || requestedIP.IsUnspecified() {
		return false
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	localHost, localPort, err := net.SplitHostPort(local.String())
	return err == nil && localPort == port && requestedIP.Equal(net.ParseIP(localHost))
}
