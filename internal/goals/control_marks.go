package goals

import (
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// controlMarks is the little in-process state a Stop needs without waiting for any goal's lock, which
// is held while that goal's file is written (a goal body can take seconds to save). It has its own lock,
// held only for map reads and writes.
//
//   - stopping: goals with a Stop in flight. The Stop cancels the goal's running turns before it saves
//     the Stopped state, so the turns' end must not start a continuation, bind an inbox item or be
//     classified as a failure while the file still reads Active.
//   - resuming: goals with a Resume in flight, from before its save until its kickoff returned (resume_mark.go).
//   - primary: the goal's primary operations captured in this process, a copy of the primary entries
//     of opMemory.snapshots kept so a Stop can find them without a goal or operation lock.
type controlMarks struct {
	mu       sync.Mutex
	stopping map[seam.OpaqueID]int
	resuming map[seam.OpaqueID]int
	primary  map[seam.OpaqueID]map[seam.OpaqueID]seam.GoalExecutionSnapshot
}

// notePrimary remembers a primary operation's snapshot. The caller holds the operation's or the new goal's lock (it just wrote the snapshot).
func (m *controlMarks) notePrimary(snap seam.GoalExecutionSnapshot) {
	if snap.WorkRole != "primary" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.primary == nil {
		m.primary = map[seam.OpaqueID]map[seam.OpaqueID]seam.GoalExecutionSnapshot{}
	}
	if m.primary[snap.GoalID] == nil {
		m.primary[snap.GoalID] = map[seam.OpaqueID]seam.GoalExecutionSnapshot{}
	}
	m.primary[snap.GoalID][snap.OperationID] = snap
}

// goalStopping reports whether a Stop of this goal is in flight. It takes no goal lock.
func (s *Store) goalStopping(goalID seam.OpaqueID) bool {
	s.ctl.mu.Lock()
	defer s.ctl.mu.Unlock()
	return s.ctl.stopping[goalID] > 0
}

// GoalStopBegin is what BeginGoalStop found.
type GoalStopBegin struct {
	// Operations are the goal's primary operations captured in this process, oldest first. Some may
	// have ended; cancelling them reports that.
	Operations []seam.GoalOperationReference
	// AlreadyStopping is true when another Stop of this goal was already in flight.
	AlreadyStopping bool
}

// BeginGoalStop marks the goal as stopping and lists the primary operations to cancel. It does not
// wait for any goal lock. An agent may stop only its own goal: a captured operation of another agent's
// refuses the command before anything is cancelled (the store's own check at save time is the
// authority for a goal with no running operation). Pair every successful call with EndGoalStop.
func (s *Store) BeginGoalStop(goalID seam.OpaqueID, caller seam.GoalCommandContext) (GoalStopBegin, error) {
	if s == nil || goalID == "" {
		return GoalStopBegin{}, refuse(seam.CodeJobInvalid, "goals: stop needs the exact goal id")
	}
	s.ctl.mu.Lock()
	defer s.ctl.mu.Unlock()
	snaps := make([]seam.GoalExecutionSnapshot, 0, len(s.ctl.primary[goalID]))
	for _, snap := range s.ctl.primary[goalID] {
		if caller.PrincipalID == "" || snap.PrincipalID != caller.PrincipalID {
			return GoalStopBegin{}, refuse(seam.CodeJobMissing, "goals: goal %s does not exist", goalID)
		}
		if caller.Actor == seam.GoalActorPrimaryAgent && snap.StandingAgentID != caller.StandingAgentID {
			return GoalStopBegin{}, refuse(seam.CodeJobInvalid, "goals: this goal belongs to another agent; only its own agent or the operator may stop it")
		}
		snaps = append(snaps, snap)
	}
	sort.Slice(snaps, func(i, j int) bool {
		if !snaps[i].CapturedAt.Equal(snaps[j].CapturedAt) {
			return snaps[i].CapturedAt.Before(snaps[j].CapturedAt)
		}
		return snaps[i].OperationID < snaps[j].OperationID
	})
	out := GoalStopBegin{AlreadyStopping: s.ctl.stopping[goalID] > 0}
	for _, snap := range snaps {
		out.Operations = append(out.Operations, seam.GoalOperationReference{OperationID: snap.OperationID, Role: "primary"})
	}
	if s.ctl.stopping == nil {
		s.ctl.stopping = map[seam.OpaqueID]int{}
	}
	s.ctl.stopping[goalID]++
	return out, nil
}

// EndGoalStop clears the mark BeginGoalStop set, once the Stop's save has succeeded or failed.
func (s *Store) EndGoalStop(goalID seam.OpaqueID) {
	s.ctl.mu.Lock()
	remaining := s.ctl.stopping[goalID]
	if remaining > 1 {
		s.ctl.stopping[goalID]--
		s.ctl.mu.Unlock()
		return
	}
	delete(s.ctl.stopping, goalID)
	s.ctl.mu.Unlock()
	if remaining == 1 {
		// A failed Stop has no file write to wake the held child inboxes.
		s.logEvent("goal stop mark cleared", "goal_id", goalID, "receipt", true)
		s.watch.WakeAll()
	}
}

// stoppingDecision is the answer to a continuation boundary that arrives while a Stop is in flight:
// the goal is not continued. Nothing is saved; the Stop's own receipt is the record.
func stoppingDecision(obs seam.GoalContinuationObservation) seam.GoalContinuationDecision {
	return seam.GoalContinuationDecision{DecisionID: seam.NewOpaqueID(), GoalID: obs.GoalID, BoundaryOperationID: obs.BoundaryOperationID,
		BoundaryCommandID: obs.BoundaryCommandID, Outcome: seam.GoalBoundaryNotActive, Reason: "stopping", RecordedAt: time.Now().UTC()}
}
