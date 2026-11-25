package ownership

import "github.com/jeffpierce/gormlin/internal/seam"

// Allow agent applies to work that asks for the browser after it with a human
// message the grant has not already seen. The order is a sequence, never a
// clock (gormlin_bugs:264: a clock step back between Allow agent and the next
// message refused the agent though the person did send a new message).
//
// a.grant counts Allow agent clicks in this run. Each operation that asks for
// the browser is sighted once per human message: the sighting keeps the grant
// that was current then. An operation sighted under an earlier grant, still on
// the same human message, is the displaced or refused work the grant does not
// cover; a newer human message (a new operation, or one delivered into the
// running one) is sighted afresh under the current grant.
type grantSight struct {
	grant      uint64
	humanInput seam.OpaqueID
	lifetime   <-chan struct{}
}

// sightLocked records one ask for the browser and returns its sighting.
// Sightings of finished operations are dropped first. Caller holds a.mu.
func (a *Authority) sightLocked(operation, humanInput seam.OpaqueID, lifetime <-chan struct{}) grantSight {
	for id, s := range a.seen {
		if done(s.lifetime) {
			delete(a.seen, id)
		}
	}
	s, ok := a.seen[operation]
	if !ok || s.humanInput != humanInput {
		s = grantSight{grant: a.grant, humanInput: humanInput, lifetime: lifetime}
		a.seen[operation] = s
	}
	return s
}
