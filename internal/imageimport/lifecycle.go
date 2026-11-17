package imageimport

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// markNotLive records that an upload finished; its expiry moment moved from
// its deadline to its record's expiry, so the expiry timer is armed again.
func (s *Service) markNotLive(ss *session) {
	s.mu.Lock()
	changed := ss.counted
	if ss.counted {
		ss.counted = false
		if s.live > 0 {
			s.live--
		}
	}
	s.mu.Unlock()
	if changed {
		s.wake.Raise()
	}
}

func (s *Service) trimTerminals() {
	s.mu.Lock()
	type candidate struct {
		id   string
		when time.Time
	}
	items := make([]candidate, 0)
	removed := false
	for id, ss := range s.sessions {
		ss.mu.Lock()
		terminal := ss.state == stateReady || ss.state == stateFailed || ss.state == stateAborted
		when := ss.terminalAt
		ss.mu.Unlock()
		if terminal {
			items = append(items, candidate{id, when})
		}
	}
	for len(items) > maxTerminalSessions {
		oldest := 0
		for i := 1; i < len(items); i++ {
			if items[i].when.Before(items[oldest].when) {
				oldest = i
			}
		}
		id := items[oldest].id
		delete(s.sessions, id)
		for key, uploadID := range s.requests {
			if uploadID == id {
				delete(s.requests, key)
			}
		}
		items = append(items[:oldest], items[oldest+1:]...)
		removed = true
	}
	s.mu.Unlock()
	if removed {
		s.wake.Raise()
	}
}

// maintenance expires upload sessions: a live upload past its deadline is
// aborted, and a finished upload's record is dropped once it expires. It
// makes one pass at start, then one when an upload is begun, finishes or is
// removed, and one at the earliest moment a session expires. With no session
// it holds no timer.
func (s *Service) maintenance() {
	s.log.Info("image import expiry started", "module", "imageimport", "receipt", true,
		"wakes_on", "an upload begun, finished or removed; the earliest moment an upload session expires")
	statewatch.Loop{Wake: s.wake.C(), Pass: s.expiryPass}.Run(s.ctx)
	s.expire()
}

func (s *Service) expiryPass(time.Time) time.Time {
	s.expire()
	next, sessions := s.nextExpiry()
	s.log.Debug("image import expiry pass", "module", "imageimport", "sessions", sessions, "next_expiry_at", next)
	return next
}

// nextExpiry is the earliest moment a session needs the expiry pass: a live
// upload's deadline, or a finished upload's record expiry. Zero with none.
func (s *Service) nextExpiry() (time.Time, int) {
	s.mu.Lock()
	all := make([]*session, 0, len(s.sessions))
	for _, ss := range s.sessions {
		all = append(all, ss)
	}
	s.mu.Unlock()
	var next time.Time
	for _, ss := range all {
		ss.mu.Lock()
		at := ss.expiresAt
		if ss.state == stateReceiving || ss.state == stateProcessing {
			at = ss.deadline
		}
		ss.mu.Unlock()
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return next, len(all)
}

func (s *Service) expire() {
	now := time.Now()
	s.mu.Lock()
	all := make([]*session, 0, len(s.sessions))
	for _, ss := range s.sessions {
		all = append(all, ss)
	}
	s.mu.Unlock()
	for _, ss := range all {
		ss.mu.Lock()
		if (ss.state == stateReceiving || ss.state == stateProcessing) && !now.Before(ss.deadline) {
			ss.state = stateAborted
			ss.errorCode, ss.errorMessage = normalizeCode("expired"), "image import upload expired"
			ss.data = nil
			ss.terminalAt, ss.expiresAt = now, now.Add(sessionTTL)
			ss.cancel()
			ss.mu.Unlock()
			s.markNotLive(ss)
			s.finished(ss.id)
			continue
		}
		terminal := (ss.state == stateReady || ss.state == stateFailed || ss.state == stateAborted) && !now.Before(ss.expiresAt)
		id := ss.id
		ss.mu.Unlock()
		if terminal {
			s.mu.Lock()
			delete(s.sessions, id)
			for key, uploadID := range s.requests {
				if uploadID == id {
					delete(s.requests, key)
				}
			}
			s.mu.Unlock()
		}
	}
	s.trimTerminals()
}
