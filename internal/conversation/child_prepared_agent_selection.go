package conversation

import "sync"

// PreparedAgentFailureSelection identifies the prepared-agent branch of one
// owned child admission. It is neither a child-effect nor a settlement receipt.
// A caller must retain it before admission and must not share it across calls.
type PreparedAgentFailureSelection struct {
	mu       sync.Mutex
	selected bool
	summary  PreparedAgentRecovery
}

func (s *PreparedAgentFailureSelection) selectFailure(summary PreparedAgentRecovery) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selected {
		return
	}
	s.selected = true
	s.summary = clonePreparedAgentRecovery(summary)
}

// Snapshot reports only the branch selected by the original admission; a
// false result does not prove that any other admission effect was absent.
func (s *PreparedAgentFailureSelection) Snapshot() (PreparedAgentRecovery, bool) {
	if s == nil {
		return PreparedAgentRecovery{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return clonePreparedAgentRecovery(s.summary), s.selected
}

func clonePreparedAgentRecovery(r PreparedAgentRecovery) PreparedAgentRecovery {
	if r.Duplicate != nil {
		d := *r.Duplicate
		r.Duplicate = &d
	}
	return r
}
