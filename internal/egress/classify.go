// Package egress filters the network destinations an agent chooses (web_fetch,
// agent browser navigation). It is not applied to destinations the operator
// configured (MCP servers, provider endpoints) nor to child processes.
package egress

import (
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var (
	cgnat    = netip.MustParsePrefix("100.64.0.0/10")
	metadata = []netip.Addr{
		netip.MustParseAddr("169.254.169.254"), netip.MustParseAddr("fd00:ec2::254"),
		netip.MustParseAddr("100.100.100.200"), netip.MustParseAddr("168.63.129.16"),
	}
)

// Denied is a refusal that names the destination, the rule and the agent.
type Denied struct {
	Destination string
	Rule        string
	Mode        seam.EgressMode
	Agent       string
}

func (d *Denied) Error() string {
	return fmt.Sprintf("egress denied: %s %s (policy %s, agent %s)", d.Destination, d.Rule, d.Mode, d.Agent)
}

// classify returns the rule an address breaks under mode, or "" when allowed.
// Link-local, metadata and Gormlin's own ports are refused in every mode.
func classify(mode seam.EgressMode, ip net.IP, port int) string {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return "is not a valid address"
	}
	addr = addr.Unmap()
	for _, m := range metadata {
		if addr == m {
			return "is a cloud metadata address"
		}
	}
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return "is link-local"
	}
	if port > 0 && isOwnPort(port) && reachesThisMachine(ip) {
		return fmt.Sprintf("is this machine, and port %d is a Gormlin listener", port)
	}
	if mode == seam.EgressDenyPrivate {
		switch {
		case addr.IsLoopback() || addr.IsUnspecified():
			return "is loopback"
		case addr.IsPrivate() || cgnat.Contains(addr):
			return "is private"
		}
	}
	return ""
}

// hostAllowed reports whether host:port matches an allowlist entry, which is
// a bare host (any port) or host:port. Hosts compare case-insensitively.
func hostAllowed(allow []string, host string, port int) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, entry := range allow {
		entry = strings.ToLower(strings.TrimSuffix(entry, "."))
		if entry == host {
			return true
		}
		if h, p, err := net.SplitHostPort(entry); err == nil && h == host && p != "" && p == fmt.Sprint(port) {
			return true
		}
	}
	return false
}
