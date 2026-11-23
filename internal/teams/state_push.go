package teams

import "github.com/jeffpierce/gormlin/internal/seam"

type sinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the Teams host the sink its changes are pushed through (topic teams, global scope). The
// composition registers the host as a state source; the router installs the sink before the first request.
func (h *Host) SetStateChangeSink(sink seam.StateChangeSink) {
	if h != nil && h.authority != nil && h.authority.store != nil {
		h.authority.store.SetStateChangeSink(sink)
	}
}

func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	s.sink.Store(&sinkBox{sink: sink})
}

// release unlocks s.mu and, when the section that just ran changed what the Teams view shows (a message, a
// delivery state, a read position, a channel), tells every window once. The push is after the unlock: the sink
// never runs under the store lock. A push carries no data; the page re-reads the projection.
func (s *Store) release() {
	moved := s.dirty
	s.dirty = false
	s.mu.Unlock()
	if !moved {
		return
	}
	s.log.Debug("teams.state_pushed", "topic", string(seam.StateTopicTeams))
	if box := s.sink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicTeams, seam.StateScopeGlobal, 0)
	}
}
