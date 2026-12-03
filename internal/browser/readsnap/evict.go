package readsnap

import "time"

// Invalidate drops every snapshot of owner (a tab that navigated or closed),
// so their cursors answer cursor_stale with that reason, and refuses a Put of
// a read whose epoch was captured before this call. Returns how many dropped.
func (s *Store) Invalidate(owner string, reason StaleReason) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markInvalidatedLocked(owner, reason)
	n := 0
	for el := s.lru.Back(); el != nil; {
		prev := el.Prev()
		if e := el.Value.(*entry); e.owner == owner {
			s.dropLocked(e, reason)
			n++
		}
		el = prev
	}
	s.log.Debug("browser read snapshots invalidated", "module", "browser", "component", "readsnap",
		"owner", owner, "reason", string(reason), "dropped", n, "store_bytes", s.total)
	return n
}

// sweepLocked drops snapshots idle for IdleTTL or longer. The LRU back is the
// least recently used, so the sweep stops at the first live one.
func (s *Store) sweepLocked(now time.Time) {
	for el := s.lru.Back(); el != nil; el = s.lru.Back() {
		e := el.Value.(*entry)
		if now.Sub(e.lastUsed) < s.opt.IdleTTL {
			return
		}
		s.dropLocked(e, ReasonExpired)
	}
}

// makeRoomLocked evicts for the incoming snapshot: the owner's least recently
// used past MaxPerOwner (routine, DEBUG), then the store's least recently used
// while over MaxStoreBytes (store pressure: one WARN per streak).
func (s *Store) makeRoomLocked(in *entry, now time.Time) {
	for s.owners[in.owner] >= s.opt.MaxPerOwner {
		var victim *entry
		for el := s.lru.Back(); el != nil; el = el.Prev() {
			if e := el.Value.(*entry); e.owner == in.owner {
				victim = e
				break
			}
		}
		if victim == nil {
			break
		}
		s.log.Debug("browser read snapshot evicted: owner at its snapshot limit", "module", "browser",
			"component", "readsnap", "snapshot_id", victim.id, "owner", victim.owner, "kind", victim.kind,
			"max_per_owner", s.opt.MaxPerOwner)
		s.dropLocked(victim, ReasonEvicted)
	}
	pressured := false
	for s.total+in.cost > s.opt.MaxStoreBytes && s.lru.Len() > 0 {
		victim := s.lru.Back().Value.(*entry)
		pressured = true
		s.log.Debug("browser read snapshot evicted: store over its byte total", "module", "browser",
			"component", "readsnap", "snapshot_id", victim.id, "owner", victim.owner, "kind", victim.kind,
			"victim_bytes", victim.cost, "incoming_bytes", in.cost, "store_bytes", s.total,
			"max_store_bytes", s.opt.MaxStoreBytes)
		s.dropLocked(victim, ReasonEvicted)
		if s.streak.note(now) {
			s.log.Warn("browser read snapshot store under pressure: evicting unexpired snapshots",
				"module", "browser", "component", "readsnap", "streak_evictions", s.streak.count,
				"streak_ms", now.Sub(s.streak.start).Milliseconds(), "store_bytes", s.total,
				"max_store_bytes", s.opt.MaxStoreBytes, "incoming_owner", in.owner, "incoming_bytes", in.cost)
		}
	}
	if !pressured && s.streak.count > 0 {
		s.log.Debug("browser read snapshot store pressure streak ended", "module", "browser",
			"component", "readsnap", "streak_evictions", s.streak.count, "warned", s.streak.warned)
		s.streak = pressureStreak{}
	}
}

func (s *Store) dropLocked(e *entry, reason StaleReason) {
	s.lru.Remove(e.elem)
	delete(s.byID, e.id)
	if s.owners[e.owner]--; s.owners[e.owner] <= 0 {
		delete(s.owners, e.owner)
	}
	s.total -= e.cost
	s.tombs.put(e.id, reason)
	s.log.Debug("browser read snapshot dropped", "module", "browser", "component", "readsnap",
		"snapshot_id", e.id, "owner", e.owner, "kind", e.kind, "reason", string(reason),
		"freed_bytes", e.cost, "store_bytes", s.total)
}

// pressureStreak counts consecutive store-pressure evictions. A streak warns
// once: at its 3rd eviction, or at an eviction 30 s or more after it began. A
// snapshot stored without pressure eviction ends the streak.
type pressureStreak struct {
	count  int
	start  time.Time
	warned bool
}

const (
	streakWarnEvictions = 3
	streakWarnAfter     = 30 * time.Second
)

func (p *pressureStreak) note(now time.Time) bool {
	if p.count == 0 {
		p.start = now
	}
	p.count++
	if p.warned || (p.count < streakWarnEvictions && now.Sub(p.start) < streakWarnAfter) {
		return false
	}
	p.warned = true
	return true
}

// tombRing remembers the last N dropped snapshot ids and why they went.
type tombRing struct {
	reasons map[string]StaleReason
	order   []string
	next    int
}

func newTombRing(n int) tombRing {
	return tombRing{reasons: make(map[string]StaleReason, n), order: make([]string, n)}
}

func (t *tombRing) put(id string, reason StaleReason) {
	if old := t.order[t.next]; old != "" {
		delete(t.reasons, old)
	}
	t.order[t.next] = id
	t.reasons[id] = reason
	t.next = (t.next + 1) % len(t.order)
}

func (t *tombRing) get(id string) (StaleReason, bool) {
	r, ok := t.reasons[id]
	return r, ok
}
