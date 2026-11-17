package heartbeat

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stateSinkBox struct{ sink seam.StateChangeSink }

// stateSinkRef holds the sink without a lock, so changed() is safe while the store's mutex is held.
type stateSinkRef struct{ ref atomic.Pointer[stateSinkBox] }

// SetStateChangeSink gives the store the sink schedule and occurrence changes are pushed through.
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	s.sink.ref.Store(&stateSinkBox{sink: sink})
}

// changed reports that the saved schedules or their last occurrences moved. Every schedule write, claim and
// occurrence resolution is saved through persistLocked, so it is the one place that reports them.
func (s *Store) changed() {
	s.watch.WakeAll()
	if box := s.sink.ref.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicHeartbeat, seam.StateScopeGlobal, 0)
	}
}
