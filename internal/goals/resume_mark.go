package goals

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// errGoalResuming is why a child-job wake is held while its goal is being resumed.
var errGoalResuming = errors.New("goal child wake waits: a Resume of this goal has not decided its next step yet")

// BeginGoalResume marks the goal as being resumed. The Resume decides how the goal goes on, so the wake of a child
// job that ended before it leaves the goal alone until EndGoalResume. The mark lives in this process only: a Resume
// that ended with its process, or that decided nothing, does not hold the wake.
func (s *Store) BeginGoalResume(goalID seam.OpaqueID) {
	s.ctl.mu.Lock()
	defer s.ctl.mu.Unlock()
	if s.ctl.resuming == nil {
		s.ctl.resuming = map[seam.OpaqueID]int{}
	}
	s.ctl.resuming[goalID]++
}

// EndGoalResume clears the mark BeginGoalResume set, once the Resume's kickoff returned.
func (s *Store) EndGoalResume(goalID seam.OpaqueID) {
	s.ctl.mu.Lock()
	s.ctl.resuming[goalID]--
	ended := s.ctl.resuming[goalID] <= 0
	if ended {
		delete(s.ctl.resuming, goalID)
	}
	s.ctl.mu.Unlock()
	if ended {
		// A Resume that decided nothing may have written nothing after its save: a wake held for it is checked again.
		s.watch.WakeAll()
	}
}

// goalResuming reports a Resume that may not have decided yet: one in flight in this process, or one saved before
// the host was ready, which the host's first check-in pass starts (startup_resume.go).
func (s *Store) goalResuming(g *goal) bool {
	if startupResumeReceipt(g) != nil {
		return true
	}
	s.ctl.mu.Lock()
	defer s.ctl.mu.Unlock()
	return s.ctl.resuming[g.id()] > 0
}
