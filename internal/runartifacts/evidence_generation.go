package runartifacts

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// What this package keeps in process for a run (its evidence exports, its
// transcript status, the receipts of Open and diff actions) changes no other
// owner's state, so the package counts each change per run itself. A cached
// catalog part built at one count is rebuilt once the count has moved.

// evidencePushGap bounds how often evidence changes are pushed. The marker
// names no run, so the changes of every run within one gap share one push: the
// evidence pass after a start, which exports every run's transcripts again,
// pushes once per gap instead of once per run.
const evidencePushGap = time.Second

// evidenceChanged records a change of a run's evidence and tells the pushed
// views of DAG runs, so a page showing the run's artifacts reads them again.
func (s *Store) evidenceChanged(run seam.OpaqueID) {
	s.noteChange(run)
	s.sinkMu.Lock()
	if s.sink == nil || s.pushPending {
		s.sinkMu.Unlock()
		return
	}
	s.pushPending = true
	s.sinkMu.Unlock()
	time.AfterFunc(evidencePushGap, func() {
		s.sinkMu.Lock()
		sink := s.sink
		s.pushPending = false
		s.sinkMu.Unlock()
		if sink != nil {
			sink.Changed(seam.StateTopicDAG, seam.StateScopeGlobal, 0)
		}
	})
}

// openChanged records a change of a run's Open or diff receipts. The page that
// issued the action reads the run again when its reply arrives, so nothing is
// pushed.
func (s *Store) openChanged(run seam.OpaqueID) { s.noteChange(run) }

func (s *Store) noteChange(run seam.OpaqueID) {
	s.genMu.Lock()
	defer s.genMu.Unlock()
	if s.gens == nil {
		s.gens = make(map[seam.OpaqueID]uint64)
	}
	s.gens[run]++
}

// evidenceGeneration is the run's change count in this process.
func (s *Store) evidenceGeneration(run seam.OpaqueID) uint64 {
	s.genMu.Lock()
	defer s.genMu.Unlock()
	return s.gens[run]
}

// SetStateChangeSink gives the store the sink its evidence changes are pushed
// through (internal/bridge/state_push.go).
func (s *Store) SetStateChangeSink(sink seam.StateChangeSink) {
	if s == nil {
		return
	}
	s.sinkMu.Lock()
	defer s.sinkMu.Unlock()
	s.sink = sink
}
