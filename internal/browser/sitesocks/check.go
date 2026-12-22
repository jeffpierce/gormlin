package sitesocks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/egress"
)

func (l *Listener) refuse(host string, port int, open bool, err error) {
	l.refused.Add(1)
	l.options.Refused(host, port, open, err)
}

func target(host string, port int) string {
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/"
}

// check returns the addresses the connection may go to. One address the rules
// refuse refuses the name. checked reports whether any rules apply.
func (l *Listener) check(host string, port int) (ips []net.IPAddr, checked bool, err error) {
	policies := l.options.Policies(host, port)
	checked = len(policies) > 0
	var address []egress.ConfiguredPolicy
	for _, policy := range policies {
		_, _, needsAddresses, err := policy.Target(target(host, port))
		if err != nil {
			return nil, checked, err
		}
		if needsAddresses {
			address = append(address, policy)
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IPAddr{{IP: ip}}
	} else {
		ctx, cancel := context.WithTimeout(l.ctx, resolveTime)
		defer cancel()
		ips, err = l.options.Resolve(ctx, host)
		if err == nil && len(ips) == 0 {
			err = errors.New("no address")
		}
		if err != nil {
			return nil, checked, fmt.Errorf("%s could not be resolved for the site check: %w", host, err)
		}
	}
	for _, policy := range address {
		if err := policy.Addresses(host, port, ips); err != nil {
			return nil, checked, err
		}
	}
	return ips, checked, nil
}

// allowed applies the rules as they are now to one address already connected.
func (l *Listener) allowed(host string, port int, ip net.IP) error {
	for _, policy := range l.options.Policies(host, port) {
		_, _, needsAddresses, err := policy.Target(target(host, port))
		if err == nil && needsAddresses {
			err = policy.Addresses(host, port, []net.IPAddr{{IP: ip}})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Recheck applies changed rules, or rules that newly apply to a host, to the
// connections already open.
func (l *Listener) Recheck() {
	type closed struct {
		host string
		port int
		err  error
	}
	var gone []closed
	l.mu.Lock()
	for c := range l.open {
		if c.server == nil {
			continue // serve checks it once it is connected
		}
		if err := l.allowed(c.host, c.port, c.ip); err != nil {
			c.close()
			gone = append(gone, closed{c.host, c.port, err})
		}
	}
	l.mu.Unlock()
	for _, c := range gone {
		l.refuse(c.host, c.port, true, c.err)
	}
}
