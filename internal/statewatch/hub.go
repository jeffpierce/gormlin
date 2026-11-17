// Package statewatch hands the pushed state topics to in-process services, so
// a service wakes when the state it reads may have changed instead of reading
// it again on a clock. Owners already report "this topic moved" through
// seam.StateChangeSink after each commit; the hub is one more receiver of that
// same report.
package statewatch

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Hub raises the signals subscribed to a topic whenever that topic is reported
// changed. It never blocks the reporting owner and never calls back into it.
// The zero Hub is ready to use.
type Hub struct {
	mu   sync.RWMutex
	subs map[*Signal]struct{}
}

func NewHub() *Hub { return &Hub{subs: map[*Signal]struct{}{}} }

// Subscribe returns a signal raised whenever one of topics changes; with no
// topics it is raised for every topic. A nil hub returns a signal that only
// its holder raises.
func (h *Hub) Subscribe(topics ...seam.StateTopic) *Signal {
	s := NewSignal()
	if h == nil {
		return s
	}
	if len(topics) > 0 {
		s.topics = make(map[seam.StateTopic]bool, len(topics))
		for _, topic := range topics {
			s.topics[topic] = true
		}
	}
	s.hub = h
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[*Signal]struct{}{}
	}
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

// Changed implements seam.StateChangeSink.
func (h *Hub) Changed(topic seam.StateTopic, _ string, _ int64) {
	if h == nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for s := range h.subs {
		if s.topics == nil || s.topics[topic] {
			s.Raise()
		}
	}
}

// WakeAll raises every subscriber once. Composition calls it when the owners'
// reports start reaching the hub, so a change made before then is read.
func (h *Hub) WakeAll() {
	if h == nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for s := range h.subs {
		s.Raise()
	}
}

func (h *Hub) remove(s *Signal) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

var _ seam.StateChangeSink = (*Hub)(nil)
