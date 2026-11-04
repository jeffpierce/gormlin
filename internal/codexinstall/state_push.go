package codexinstall

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stateSinkBox struct{ sink seam.StateChangeSink }

type stateSinkRef struct{ ref atomic.Pointer[stateSinkBox] }

// SetStateChangeSink gives the service the sink its install observation is pushed through.
func (s *Service) SetStateChangeSink(sink seam.StateChangeSink) {
	s.sink.ref.Store(&stateSinkBox{sink: sink})
}

// changed reports that the install observation moved (started, cancelling, exited, finished). Every update of the
// retained observation passes one of its call sites, and it takes no lock, so it is safe under s.mu.
func (s *Service) changed() {
	if box := s.sink.ref.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicCodexInstall, seam.StateScopeGlobal, 0)
	}
}
