package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// The startup graph survives Stay, but requests from the canceled epoch do not.
func (s *StartupSession) BeginReversibleClose() {
	s.mu.Lock()
	if s.closed || s.closing {
		s.mu.Unlock()
		return
	}
	s.closing = true
	queued := s.takeAllWaitingLocked()
	s.mu.Unlock()
	for _, q := range queued {
		s.replyFixed(q.env, seam.CodeCancelled, "The request was cancelled before startup completed.")
	}
}

func (s *StartupSession) ResumeAfterDeclinedClose() {
	s.mu.Lock()
	if !s.closed {
		s.closing = false
	}
	s.mu.Unlock()
}
