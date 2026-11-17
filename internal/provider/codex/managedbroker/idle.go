package managedbroker

// A Codex process that ran a turn stays for the next turn of the same home: a
// participant's release ends its turn, not the process, so the next turn
// attaches to the running app-server instead of launching and signing in a
// new one. The process ends when the coordinator closes (the app closes), when
// its route is retired, when the home is needed under another identity (a
// refreshed credential generation, a new route generation, an updated Codex,
// or the account's home moved), when the process failed, or when a thread on
// it is fenced (only a new process clears a fence). Nothing here ends on a
// clock.

// keepIdleLocked reports whether an unused, open process stays for the next
// turn of its home.
func (b *broker) keepIdleLocked() bool {
	c := b.owner
	if !b.servedDispatch || c.closed || c.retired[b.key.route] || b.err != nil || b.process == nil ||
		len(b.fences) > 0 || b.retentionErr != nil || b.lateErr != nil {
		return false
	}
	for _, other := range c.brokers {
		if other != b && !other.closing && sharesHome(other.key, b.key) {
			return false
		}
	}
	return true
}

// closeIdlePeersLocked ends kept processes that hold the home a new process
// identity needs. Busy ones end when their last participant is released,
// because the new identity is then waiting on the same home.
func (c *Coordinator) closeIdlePeersLocked(fresh *broker) {
	for _, other := range c.brokers {
		if other != fresh && !other.closing && sharesHome(other.key, fresh.key) {
			other.record(nil, "idle_replaced", "none", "replacing_route_generation", fresh.key.route.generation,
				"replacing_credential_generation", fresh.key.generation, "replacing_launch_fingerprint", fresh.key.fingerprint)
			other.closeIfUnusedLocked()
		}
	}
}

// closeRetiredIdleLocked ends kept processes of a retired route.
func (c *Coordinator) closeRetiredIdleLocked(r route) {
	for _, b := range c.brokers {
		if b.key.route == r && !b.closing {
			b.closeIfUnusedLocked()
		}
	}
}

func sharesHome(a, b processKey) bool {
	return a.path == b.path || a.affinity.HomeID == b.affinity.HomeID || a.account == b.account
}
