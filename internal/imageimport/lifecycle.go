package imageimport

import "time"

func (s *Service) markNotLive(ss *session) {
	s.mu.Lock()
	if ss.counted {
		ss.counted = false
		if s.live > 0 {
			s.live--
		}
	}
	s.mu.Unlock()
}

func (s *Service) trimTerminals() {
	s.mu.Lock()
	type candidate struct {
		id   string
		when time.Time
	}
	items := make([]candidate, 0)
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
	}
	s.mu.Unlock()
}

func (s *Service) maintenance() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.expire()
		case <-s.ctx.Done():
			s.expire()
			return
		}
	}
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
