package toolface

import (
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
)

// SessionHabituation is the bounded process-local 20-minute re-injection
// suppression keyed by caller session, database, and memory id. It owns no
// durable bytes. Separate instances keep toolface sessions and chat
// conversations in distinct habituation domains.
type SessionHabituation struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func NewSessionHabituation() *SessionHabituation { return &SessionHabituation{} }

// Filter drops recently injected hits and records only hits that survive.
// Admission happens upstream; a suppressed hit cannot consume a showing.
func (s *SessionHabituation) Filter(sessionID string, hits []palace.WhiffRenderedHit, window time.Duration, now time.Time) []palace.WhiffRenderedHit {
	if s == nil || window <= 0 || len(hits) == 0 {
		return hits
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = make(map[string]time.Time)
	}
	for key, shown := range s.seen {
		if now.Sub(shown) >= window {
			delete(s.seen, key)
		}
	}
	kept := hits[:0]
	for _, hit := range hits {
		key := fmt.Sprintf("%s|%s:%d", sessionID, hit.Database, hit.MemoryID)
		if last, ok := s.seen[key]; ok && now.Sub(last) < window {
			continue
		}
		s.seen[key] = now
		kept = append(kept, hit)
	}
	return kept
}
