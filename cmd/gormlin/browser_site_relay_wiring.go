package main

import (
	"context"
	"log/slog"
)

type relayLog struct {
	log     *slog.Logger
	private bool
	port    int
}

func (l *relayLog) args(state string, more []any) []any {
	return append([]any{"module", "browser", "receipt", true, "state", state, "private_profile", l.private, "relay_port", l.port}, more...)
}
func (l *relayLog) info(state string, more ...any) {
	l.log.Info("browser site relay", l.args(state, more)...)
}
func (l *relayLog) warn(state string, more ...any) {
	l.log.Warn("browser site relay", l.args(state, more)...)
}
func (l *relayLog) debug(state string, more ...any) {
	l.log.Debug("browser site relay", l.args(state, more)...)
}

// joinSiteRelay puts the tab's connections under the address check before the
// agent's first request leaves. The caller drives the tab, then calls joined.
func (b *browserWiring) joinSiteRelay(ctx context.Context, id int, d *siteDriver) (joined func(), err error) {
	joined = func() {}
	if !b.siteRulesFor(d.agent) {
		return joined, nil // siteRulesChanged does it when a rule arrives
	}
	current := (*b.siteGate.drivers.Load())[id]
	if !current.active() || current.operation != d.operation || current.agent != d.agent {
		current = nil
	} else if current.relay.Load().standing() {
		return joined, nil
	}
	use, joined, err := b.siteRelays.join(ctx, d)
	if err != nil {
		return nil, err
	}
	d.relay.Store(use)
	if current != nil { // it stays the tab's driver
		current.relay.Store(use)
	}
	return joined, nil
}

// siteRelayRulesChanged applies changed rules to the relays, and puts a tab
// whose agent got its first rule under one.
func (b *browserWiring) siteRelayRulesChanged() {
	for i := range b.siteGate.relays {
		if r := b.siteGate.relays[i].Load(); r != nil {
			r.listener.Recheck()
		}
	}
	for id, d := range *b.siteGate.drivers.Load() {
		if !d.needsRelay || !d.active() || !b.siteRulesFor(d.agent) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*relaySettleTime)
		joined, err := b.joinSiteRelay(ctx, id, d)
		cancel()
		if err != nil {
			b.log.Warn("browser site driver", "module", "browser", "receipt", true, "state", "refused", "cause", "address_check_not_in_force",
				"tab_id", d.tabID, "browser_id", id, "operation_id", d.operation, "agent_id", d.agent, "error", err.Error(), "effect", "its_requests_are_refused")
			continue
		}
		joined()
	}
}
