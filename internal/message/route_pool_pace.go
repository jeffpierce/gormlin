package message

import "time"

// coolingUntil reports an unexpired cooldown on the exact account route: the
// pacer's own observation that this route was rate limited or erroring. It
// reads the schedule only; it never waits and never changes it.
func (p *providerPacer) coolingUntil(key providerRouteKey) (until time.Time, cause string, ok bool) {
	if p == nil {
		return time.Time{}, "", false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	state := p.routes[key]
	if !state.blockedUntil.After(time.Now()) {
		return time.Time{}, "", false
	}
	return state.blockedUntil, state.blockedCause, true
}
