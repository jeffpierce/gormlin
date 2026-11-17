package alerts

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stateSinkBox struct{ sink seam.StateChangeSink }

// stateSinkRef holds the sink without a lock, so changed() is safe wherever the caller holds s.mu.
type stateSinkRef struct{ ref atomic.Pointer[stateSinkBox] }

// SetStateChangeSink gives the store the sink the alert view is pushed through.
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	s.sink.ref.Store(&stateSinkBox{sink: sink})
}

// changed reports that the alert view moved: a recorded or retired event, a preference, or a delivery line.
// Events derived from the jobs home and the usage log are reported by those owners (jobfiles, usage).
func (s *Store) changed() {
	s.watch.WakeAll()
	if box := s.sink.ref.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicAlerts, seam.StateScopeGlobal, 0)
	}
}
