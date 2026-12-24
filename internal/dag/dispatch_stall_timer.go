package dag

import (
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stallTimers arms one timer per admitted attempt that has not started, for
// the moment it would be stalled. Nothing polls: a fired timer asks the
// executor for one pass, whose reconcile applies the decision
// (observeDispatchStall). Timers are not saved; Reconcile re-arms every
// still-unstarted attempt it sees, which includes the catch-up pass after a
// restart.
type stallTimers struct {
	mu     sync.Mutex
	armed  map[seam.OpaqueID]*time.Timer
	retry  map[seam.OpaqueID]*time.Timer // wakes for waiting tasks, by the failed attempt (transient_retry_run.go); the same wake serves both
	warned map[seam.OpaqueID]struct{}    // attempts already logged as stalled in this process: one warn each, no re-arming
	wake   func()
}

// markWarned records that the stall of an attempt was logged and reports whether
// this is the first time. A warned attempt is not armed again, so a stalled
// attempt does not wake the executor every second.
func (t *stallTimers) markWarned(attemptID seam.OpaqueID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, done := t.warned[attemptID]; done {
		return false
	}
	if t.warned == nil || len(t.warned) >= 4096 {
		t.warned = make(map[seam.OpaqueID]struct{})
	}
	t.warned[attemptID] = struct{}{}
	return true
}

func (t *stallTimers) hasWarned(attemptID seam.OpaqueID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, done := t.warned[attemptID]
	return done
}

// SetDispatchStallWake installs the executor's wake-up. The DAG control
// service sets it when it starts and clears it (nil) when it stops.
func (s *Store) SetDispatchStallWake(wake func()) {
	s.stall.mu.Lock()
	s.stall.wake = wake
	s.stall.mu.Unlock()
}

// armDispatchStall arms the stall check for an attempt unless one is armed.
func (s *Store) armDispatchStall(runID, attemptID seam.OpaqueID, started time.Time) {
	if started.IsZero() {
		return
	}
	// A second past the bound, so the decision sees the bound has passed.
	delay := max(time.Until(started.Add(dispatchStallAfter+time.Second)), time.Second)
	s.stall.mu.Lock()
	defer s.stall.mu.Unlock()
	if s.stall.armed[attemptID] != nil {
		return
	}
	if s.stall.armed == nil {
		s.stall.armed = make(map[seam.OpaqueID]*time.Timer)
	}
	s.stall.armed[attemptID] = time.AfterFunc(delay, func() { s.dispatchStallDue(runID, attemptID) })
	s.log.Debug("DAG dispatch stall check armed", "module", "dag", "run_id", runID, "attempt_id", attemptID, "due_in", delay.Round(time.Second).String())
}

func (s *Store) dispatchStallDue(runID, attemptID seam.OpaqueID) {
	s.stall.mu.Lock()
	delete(s.stall.armed, attemptID)
	wake := s.stall.wake
	s.stall.mu.Unlock()
	if s.lifetime.Err() != nil {
		return
	}
	if wake == nil {
		s.log.Warn("DAG dispatch stall check due but no executor is attached", "module", "dag", "run_id", runID, "attempt_id", attemptID,
			"effect", "the stall is decided at the next reconcile pass")
		return
	}
	s.log.Debug("DAG dispatch stall check due", "module", "dag", "run_id", runID, "attempt_id", attemptID, "effect", "executor woken for one reconcile pass")
	wake()
}

// armUnstartedAttempts arms the check for every current attempt of a run copy
// that is admitted and shows no start.
func (s *Store) armUnstartedAttempts(run *runDoc, seen []observed) {
	for _, o := range seen {
		t, a := run.attempt(o.attempt)
		if a == nil || a.Reason == reasonDispatchStalled || s.stall.hasWarned(a.ID) || t.State != "pending" || !dispatchUnstarted(run, t, a, o) {
			continue
		}
		s.armDispatchStall(run.RunID, a.ID, s.stallClock(a))
	}
}
