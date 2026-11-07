package jobfiles

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stateSinkBox struct{ sink seam.StateChangeSink }

// stateSinkRef holds the sink without a lock, so a change can be reported while the store's mutex is held.
type stateSinkRef struct{ ref atomic.Pointer[stateSinkBox] }

// SetStateChangeSink gives the store the sink the pushed views of the jobs home go through.
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	s.sink.ref.Store(&stateSinkBox{sink: sink})
}

// changed reports that a job file of this kind was written, moved or deleted. A kind of "" means the kind
// is not known at that point (a move, a delete), so every view that reads any kind is told. The jobs home is
// the one place every job write passes through, which is why the topics derived from it are published here.
func (s *Store) changed(kind string) {
	box := s.sink.ref.Load()
	if box == nil || box.sink == nil {
		return
	}
	box.sink.Changed(seam.StateTopicJobs, seam.StateScopeGlobal, 0)
	if kind == "command" || kind == "dag" || kind == "" {
		// The host-wide work count reads running command-job files and DAG holds. A job settling writes no
		// conversation line, so without this the header chip kept its last count until some conversation wrote.
		box.sink.Changed(seam.StateTopicGlobalWork, seam.StateScopeGlobal, 0)
	}
	if kind == "dag" || kind == "" {
		// DAG runs and holds are job files of this kind (internal/dag persists every run through here).
		box.sink.Changed(seam.StateTopicDAG, seam.StateScopeGlobal, 0)
	}
	if kind == "dag" || kind == "goal" || kind == "" {
		// The alert list is derived from DAG runs (held, failed, done) and from goals (blocked).
		box.sink.Changed(seam.StateTopicAlerts, seam.StateScopeGlobal, 0)
	}
}
