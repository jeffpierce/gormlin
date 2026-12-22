package egress

import (
	"net"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ConfiguredPolicy is one agent's explicit site policy (deny_private or
// allowlist). It applies in every permission tier. The browser checks each
// request with it in two halves, because its callers on CEF threads may not
// resolve a name or wait for a lock: Target is the half that needs neither.
// The caller owns the receipt for the request it cancels.
type ConfiguredPolicy struct {
	agent string
	mode  seam.EgressMode
	allow []string
}

// ConfiguredFor finds agent's explicit policy in rows. ok is false when none is
// configured.
func ConfiguredFor(rows []seam.AgentEgress, agent string) (policy ConfiguredPolicy, ok bool) {
	for _, row := range rows {
		if row.Agent == agent {
			explicit := row.Mode == seam.EgressDenyPrivate || row.Mode == seam.EgressAllowlist
			return ConfiguredPolicy{agent: agent, mode: row.Mode, allow: row.Allow}, explicit
		}
	}
	return ConfiguredPolicy{}, false
}

// Target applies every rule the URL alone can settle. needsAddresses reports
// that the host's addresses still have to pass Addresses. It takes no lock and
// makes no system call.
func (p ConfiguredPolicy) Target(raw string) (host string, port int, needsAddresses bool, err error) {
	host, port, network, err := networkTarget(raw)
	if err != nil || !network {
		return host, port, false, err
	}
	if err := (&Guard{}).checkHost(p.agent, p.mode, p.allow, host, port, "request"); err != nil {
		return host, port, false, err
	}
	// An allowlisted literal address is the operator naming that address.
	return host, port, p.mode != seam.EgressAllowlist || net.ParseIP(host) == nil, nil
}

// Addresses applies the address rules to every address host resolves to.
func (p ConfiguredPolicy) Addresses(host string, port int, ips []net.IPAddr) error {
	for _, ip := range ips {
		if err := (&Guard{}).checkIP(p.agent, p.mode, p.allow, host, ip.IP, port, "request"); err != nil {
			return err
		}
	}
	return nil
}
