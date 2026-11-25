package webmcp

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type stateSinkBox struct{ sink seam.StateChangeSink }

// stateSinkRef holds the sink without a lock, so changed() is safe wherever the caller holds s.mu.
type stateSinkRef struct{ ref atomic.Pointer[stateSinkBox] }

// SetStateChangeSink gives the service the sink its operator view is pushed through.
func (s *Service) SetStateChangeSink(sink seam.StateChangeSink) {
	s.sink.ref.Store(&stateSinkBox{sink: sink})
}

// changed reports that the operator view (open prompts and interactions, the active tab's registry and grants) moved.
// The active tab itself changes with the browser state event, which the page also listens to.
func (s *Service) changed() {
	if box := s.sink.ref.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicWebMCP, seam.StateScopeGlobal, 0)
	}
}

// changedBecause is changed() for a registry change made outside the inbound worker (which pushes after every
// message): a tab closing, its renderer dying, or a release the full queue handled inline. The caller has
// released s.mu.
func (s *Service) changedBecause(cause string, handle int32) {
	s.log.Info("webmcp.state_pushed", "cause", cause, "handle", handle)
	s.changed()
}
