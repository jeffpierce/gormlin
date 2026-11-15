package onboardinglocal

import (
	"net"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ownedOllamaHost represents only endpoints a directly owned HTTP daemon can
// serve itself. Proxy prefixes, TLS and external hosts remain usable when an
// independently managed configured endpoint is already reachable.
func ownedOllamaHost(endpoint string) (string, bool) {
	u, scope, err := setupEndpoint(endpoint)
	if err != nil || scope != "local" || u.Scheme != "http" || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "", false
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", false
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), true
}

// Child-only environment merge. Never print inherited values: they can contain
// credentials. Windows environment names are case-insensitive.
func withOwnedEnvironment(base []string, name, value string, caseInsensitive bool) []string {
	out := make([]string, 0, len(base)+1)
	for _, entry := range base {
		key, _, found := strings.Cut(entry, "=")
		if found && (key == name || (caseInsensitive && strings.EqualFold(key, name))) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, name+"="+value)
}

func ownedEndpointCause(platform, endpoint string) string {
	host, ok := ownedOllamaHost(endpoint)
	if !ok {
		return "owned_endpoint_unsupported"
	}
	if platform == "darwin" && host != "localhost:11434" && host != "127.0.0.1:11434" {
		return "macos_custom_endpoint_manual"
	}
	return ""
}

// Only an unreachable local server needs a launchability observation; do not
// prevent a reachable proxy, TLS endpoint or external server from being used.
func markOwnedEndpointUnavailable(state *seam.LocalModelSetupState, endpoint string) {
	if state == nil || state.EndpointScope != "local" || (state.InstallState != "installed" && state.InstallState != "missing") {
		return
	}
	if cause := ownedEndpointCause(string(state.Platform), endpoint); cause != "" {
		state.Cause = cause
	}
}
