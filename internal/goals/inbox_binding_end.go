package goals

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A continuation decision that bound an inbox item ends in exactly one recorded state: its Admission (the turn
// that took the item, message retainGoalControlAdmissions) or a "superseded" recovery record. This file holds
// the two rules that were missing (gormlin_bugs:271):
//
//   - hostTimedContinuation: a check-in, provider retry or boot restart turn is an automatic continuation, so
//     the turn that takes its item gets the control event its admission is written from. Before, only a child
//     job's end did, and 64 check-in/restart turns of one goal ran with no admission on their decisions.
//   - settleEndedBindings: an inbox item lives in its process's memory and ends with it. When a later decision
//     moves the goal past a decision whose bound item no longer exists in this process and has no admission recorded,
//     nothing can deliver, restore (restores take only the latest decision) or admit it again, so that decision
//     is recorded superseded with the cause. Before, 9 wakes queued behind a busy turn that a restart or crash
//     cut off were left bound and unadmitted forever.

// InboxBindingEndedCauseCode marks the superseded record settleEndedBindings writes. The goal store cannot see
// transcripts, so it cannot tell an item that ran without its admission being written (every check-in and restart
// turn before hostTimedContinuation existed) from one that ended with its process: the cause says both.
const InboxBindingEndedCauseCode = "inbox_item_settled_without_admission_record"

func hostTimedContinuation(d seam.GoalContinuationDecision) bool {
	if d.Outcome != seam.GoalBoundaryContinueReady || d.ContinuationCommand == "" {
		return false
	}
	switch d.Reason {
	case seam.GoalBoundaryReasonCheckIn, seam.GoalBoundaryReasonProviderRetry, seam.GoalBoundaryReasonHostRestart, seam.GoalBoundaryReasonCrashRestart:
		return true
	}
	return false
}

type endedBinding struct {
	decision seam.GoalContinuationDecision
	cause    string
}

// settleEndedBindings appends, before later is appended to g, a superseded record to every earlier decision whose
// bound item was never admitted and is not bound in this process (opMemory holds every binding this process made
// or restored; such an item may still be pending or running here and is decided by its own path). It returns the
// records for the caller to log once its save succeeds.
func (s *Store) settleEndedBindings(g *goal, later seam.GoalContinuationDecision, at time.Time) []endedBinding {
	settled := make(map[seam.OpaqueID]bool)
	for _, r := range g.body.Recovery {
		if r.Observation.Disposition == "superseded" {
			settled[r.DecisionID] = true
		}
	}
	var ended []endedBinding
	for _, d := range g.body.Decisions {
		if d.InboxBinding == nil || d.Admission != nil || settled[d.DecisionID] {
			continue
		}
		if b, held := s.ops.binding(d.InboxBinding.InboxItemID); held && b.DecisionID == d.DecisionID {
			continue
		}
		obs := seam.GoalContinuationRecoveryObservation{Disposition: "superseded", CauseCode: InboxBindingEndedCauseCode,
			Cause: "No admission was recorded for its inbox item and this process does not hold it: a turn took it without " +
				"writing the admission (check-in and restart turns before this fix), or it ended with the process that held it; decision " +
				string(later.DecisionID) + " (" + later.Outcome + ") carries the goal on.",
			Target: d.Target.Current, ObservedAt: at}
		if obs.Target.ConversationID == "" || obs.Target.StandingAgentID == "" {
			obs.Target = later.Target.Current
		}
		if !validRecoveryObservation(obs) {
			s.logWarn("goal inbox binding end not recordable", "goal_id", d.GoalID, "decision_id", d.DecisionID,
				"inbox_item_id", d.InboxBinding.InboxItemID, "cause", "decision_target_unavailable",
				"effect", "the decision stays bound with no admission")
			continue
		}
		g.body.Recovery = append(g.body.Recovery, recoveryRecord{DecisionID: d.DecisionID, Observation: obs})
		ended = append(ended, endedBinding{decision: d, cause: obs.Cause})
	}
	return ended
}

func (s *Store) logEndedBindings(later seam.GoalContinuationDecision, ended []endedBinding) {
	for _, e := range ended {
		d := e.decision
		s.logEvent("goal inbox binding ended without admission", "receipt", true, "goal_id", d.GoalID, "decision_id", d.DecisionID,
			"decision_goal_revision", d.GoalRevision, "inbox_item_id", d.InboxBinding.InboxItemID, "reason", d.Reason,
			"boundary_operation_id", d.BoundaryOperationID, "boundary_command_id", d.BoundaryCommandID,
			"decided_at", d.RecordedAt, "later_decision_id", later.DecisionID, "later_outcome", later.Outcome,
			"disposition", "superseded", "cause_code", InboxBindingEndedCauseCode,
			"cause", "no admission recorded and the item is not held by this process (it ran unrecorded, or ended with its process)",
			"effect", "recorded superseded on its decision; no wake is replayed")
	}
}

func (s *Store) logWarn(message string, attrs ...any) {
	if s == nil || s.log == nil {
		return
	}
	s.log.Warn(message, append([]any{"module", "goals"}, attrs...)...)
}
