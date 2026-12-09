package egress

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Guard applies each agent's live egress policy. Security is read on every
// check, so an Admin edit takes effect on the next call.
type Guard struct {
	Security func() seam.SecurityConfig
	// FullAccess reports a call made under the Full tier. Full skips the
	// built-in network policy only when no explicit deny_private or allowlist
	// policy is configured. User and Admin site rules apply in every tier.
	// nil means no call is treated as Full.
	FullAccess func(context.Context) bool
	Log        *slog.Logger
	Resolver   *net.Resolver // nil uses the system resolver
}

func (g *Guard) policy(agent string) (seam.EgressMode, []string) {
	if g.Security != nil {
		for _, row := range g.Security().Egress {
			if row.Agent == agent {
				return row.Mode, row.Allow
			}
		}
	}
	return seam.EgressDefault, nil
}

func (g *Guard) refuse(agent string, mode seam.EgressMode, dest, rule, how string) *Denied {
	d := &Denied{Destination: dest, Rule: rule, Mode: mode, Agent: agent}
	if g.Log != nil {
		g.Log.Info("egress refused", "module", "egress", "receipt", true, "agent", agent, "policy", string(mode),
			"destination", dest, "rule", rule, "checked_at", how)
	}
	return d
}

// checkHost applies the allowlist rule, which needs the name the agent chose.
func (g *Guard) checkHost(agent string, mode seam.EgressMode, allow []string, host string, port int, how string) error {
	if mode != seam.EgressAllowlist || hostAllowed(allow, host, port) {
		return nil
	}
	return g.refuse(agent, mode, host, "is not on the allowlist", how)
}

// checkIP applies the address rules to one resolved address. An allowlisted
// literal IP is the operator naming that address, so only the allowlist decides.
func (g *Guard) checkIP(agent string, mode seam.EgressMode, allow []string, host string, ip net.IP, port int, how string) error {
	if mode == seam.EgressAllowlist && hostAllowed(allow, ip.String(), port) {
		return nil
	}
	checkMode := mode
	if mode == seam.EgressAllowlist {
		checkMode = seam.EgressDefault
	}
	if rule := classify(checkMode, ip, port); rule != "" {
		dest := ip.String()
		if host != "" && host != dest {
			dest = host + " (" + dest + ")"
		}
		return g.refuse(agent, mode, dest, rule, how)
	}
	return nil
}

// Dialer returns a guarded dial function for agent-chosen destinations: it
// checks the allowlist name, then the address actually being connected to,
// so a name that resolves differently later cannot slip through.
func (g *Guard) Dialer(agent string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		mode, allow := g.policy(agent)
		if g.skipNetworkPolicy(ctx, mode) {
			return (&net.Dialer{Timeout: 30 * time.Second, Resolver: g.Resolver}).DialContext(ctx, network, addr)
		}
		host, portText, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("egress: bad dial address: %w", err)
		}
		port, _ := strconv.Atoi(portText)
		if err := g.checkHost(agent, mode, allow, host, port, "dial"); err != nil {
			return nil, err
		}
		d := net.Dialer{Timeout: 30 * time.Second, Resolver: g.Resolver, Control: func(_, address string, _ syscall.RawConn) error {
			ipText, p, splitErr := net.SplitHostPort(address)
			if splitErr != nil {
				return fmt.Errorf("egress: bad connect address: %w", splitErr)
			}
			pn, _ := strconv.Atoi(p)
			return g.checkIP(agent, mode, allow, host, net.ParseIP(ipText), pn, "connect")
		}}
		return d.DialContext(ctx, network, addr)
	}
}

// full reports a call under the full permission tier.
func (g *Guard) full(ctx context.Context) bool { return g.FullAccess != nil && g.FullAccess(ctx) }

func (g *Guard) skipNetworkPolicy(ctx context.Context, mode seam.EgressMode) bool {
	return mode != seam.EgressDenyPrivate && mode != seam.EgressAllowlist && g.full(ctx)
}

// CheckURL preflights a browser destination using the same rules as Dialer.
// It does not bind the browser's subsequent DNS resolution or socket. Schemes
// that open no network connection (about:, data:, file:) pass.
func (g *Guard) CheckURL(ctx context.Context, agent, raw string) error {
	mode, allow := g.policy(agent)
	if g.skipNetworkPolicy(ctx, mode) {
		return nil
	}
	return g.checkURL(ctx, agent, raw, mode, allow)
}

// CheckConfiguredURL applies the explicit site policy in any access tier.
// Its caller owns the receipt for the actual browser request it cancels.
func (g *Guard) CheckConfiguredURL(ctx context.Context, agent, raw string) error {
	mode, allow := g.policy(agent)
	if mode != seam.EgressDenyPrivate && mode != seam.EgressAllowlist {
		return nil
	}
	quiet := *g
	quiet.Log = nil
	return quiet.checkURL(ctx, agent, raw, mode, allow)
}

// CheckBrowserDefaultURL preserves the existing default-policy preflight.
// Explicit policies are checked against CEF's actual destinations, including
// the initial request and any later hops.
func (g *Guard) CheckBrowserDefaultURL(ctx context.Context, agent, raw string) error {
	mode, _ := g.policy(agent)
	if mode == seam.EgressDenyPrivate || mode == seam.EgressAllowlist || g.full(ctx) {
		return nil
	}
	return g.checkURL(ctx, agent, raw, seam.EgressDefault, nil)
}

func (g *Guard) checkURL(ctx context.Context, agent, raw string, mode seam.EgressMode, allow []string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("egress: destination is not a valid URL")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "ws", "wss", "ftp":
	default:
		return nil
	}
	host := u.Hostname()
	port := 0
	if p := u.Port(); p != "" {
		port, _ = strconv.Atoi(p)
	} else {
		port = map[string]int{"http": 80, "ws": 80, "https": 443, "wss": 443, "ftp": 21}[strings.ToLower(u.Scheme)]
	}
	if err := g.checkHost(agent, mode, allow, host, port, "preflight"); err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip != nil {
		return g.checkIP(agent, mode, allow, "", ip, port, "preflight")
	}
	resolver := g.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	ips, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("egress: %s could not be resolved for the policy check (agent %s): %w", host, agent, err)
	}
	for _, ip := range ips {
		if err := g.checkIP(agent, mode, allow, host, ip.IP, port, "preflight"); err != nil {
			return err
		}
	}
	return nil
}
