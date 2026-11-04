// Package origin reduces a URL to the only part a secure-tab record may name:
// its origin, scheme://host[:port] in lower case. Paths, queries, fragments
// and user info never survive. Every secure-tab log line and receipt, and the
// secure reach gate, use Of; there is no second definition.
package origin

import (
	"net/url"
	"strings"
)

// Unreadable is the origin of a URL Of cannot reduce (unparsable, or cut off
// before its host ended). The reach gate refuses it when reach is restricted.
const Unreadable = "unreadable"

var defaultPorts = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443"}

// Of returns the origin of raw. Schemes without a host (about:, data:,
// javascript:, file:) reduce to "scheme:"; blob: and filesystem: URLs reduce
// to their inner origin.
func Of(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" {
		return Unreadable
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme == "blob" || scheme == "filesystem") && u.Opaque != "" {
		return Of(u.Opaque)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || scheme == "file" {
		return scheme + ":"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]" // IPv6 literal
	}
	if port := u.Port(); port != "" && port != defaultPorts[scheme] {
		host += ":" + port
	}
	return scheme + "://" + host
}

// OfTruncated is Of for a URL the engine cut short: the origin is only
// trusted when the cut came after the host ended.
func OfTruncated(raw string) string {
	rest := raw
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	} else {
		return Of(raw)
	}
	if !strings.ContainsAny(rest, "/?#") {
		return Unreadable
	}
	return Of(raw)
}
