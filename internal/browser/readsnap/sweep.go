package readsnap

import "time"

// The idle sweep. sweepLocked used to run only inside Put and Page, so an
// expired snapshot (up to MaxSnapshotBytes, and up to MaxStoreBytes in all)
// stayed in memory until the store was used again: after one big fetch_page
// call and no other, indefinitely. While the store holds anything, one timer
// is armed for the moment its least recently used snapshot reaches IdleTTL;
// when it fires it sweeps and re-arms for the next one, and an empty store
// leaves no timer behind.
//
// The timer runs on the real clock, so it is armed only for a store built
// without an injected Now: a test clock stays the only clock its store sees
// (those stores keep sweeping on use, as before).

// minSweepWait keeps a re-arm from spinning when the oldest snapshot is at
// the edge of its TTL.
const minSweepWait = 10 * time.Millisecond

// armSweepLocked arms the idle timer if none is armed and the store holds a
// snapshot. Call with s.mu held, after the store changed.
func (s *Store) armSweepLocked(now time.Time) {
	if !s.timed || s.sweepTimer != nil || s.lru.Len() == 0 {
		return
	}
	oldest := s.lru.Back().Value.(*entry)
	wait := s.opt.IdleTTL - now.Sub(oldest.lastUsed)
	if wait < minSweepWait {
		wait = minSweepWait
	}
	s.sweepTimer = time.AfterFunc(wait, s.timedSweep)
}

// timedSweep drops what expired while nobody used the store and re-arms for
// the next expiry. Each drop is logged at DEBUG by dropLocked; this adds one
// DEBUG line per sweep that freed anything.
func (s *Store) timedSweep() {
	now := s.now()
	s.mu.Lock()
	s.sweepTimer = nil
	before, bytesBefore := len(s.byID), s.total
	s.sweepLocked(now)
	dropped, freed := before-len(s.byID), bytesBefore-s.total
	s.armSweepLocked(now)
	total, count, armed := s.total, len(s.byID), s.sweepTimer != nil
	s.mu.Unlock()
	if dropped > 0 {
		s.log.Debug("browser read snapshots expired by the idle sweep", "module", "browser", "component", "readsnap",
			"dropped", dropped, "freed_bytes", freed, "store_bytes", total, "store_snapshots", count,
			"idle_ttl_ms", s.opt.IdleTTL.Milliseconds(), "rearmed", armed)
	}
}
