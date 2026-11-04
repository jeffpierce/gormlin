package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) RecordGoalContinuationAdmission(ctx context.Context, admission seam.GoalContinuationAdmission) error {
	if admission.GoalID == "" || admission.DecisionID == "" || admission.InboxItemID == "" || admission.OperationID == "" || admission.ReceiptID == "" {
		return fmt.Errorf("goals: continuation admission needs exact inbox, operation, and receipt references")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.load(admission.GoalID)
	if err != nil {
		return err
	}
	idx := -1
	for i := range g.body.Decisions {
		if g.body.Decisions[i].DecisionID == admission.DecisionID {
			idx = i
		}
	}
	if idx < 0 {
		return fmt.Errorf("goals: goal %s has no continuation decision %s", admission.GoalID, admission.DecisionID)
	}
	d := g.body.Decisions[idx]
	if d.ContinuationCommand == "" && d.Outcome != seam.GoalBoundaryJoinInbox {
		return fmt.Errorf("goals: this decision did not authorize a continuation")
	}
	if d.Outcome == seam.GoalBoundaryJoinInbox {
		found := false
		for _, id := range d.ExistingInboxItems {
			found = found || id == admission.InboxItemID
		}
		if !found {
			return fmt.Errorf("goals: join admission does not reference an observed inbox item")
		}
	} else {
		bound, ok := s.boundInboxFor(admission.DecisionID)
		if !ok {
			return fmt.Errorf("goals: decision %s has no inbox binding to admit", admission.DecisionID)
		}
		if bound != admission.InboxItemID {
			return fmt.Errorf("goals: accepted inbox item differs from the pre-dispatch binding")
		}
	}
	snapshot, hasSnapshot := s.ops.snapshots[admission.OperationID]
	if hasSnapshot {
		if snapshot.GoalID != admission.GoalID || snapshot.GoalRevision != admission.GoalRevision {
			return fmt.Errorf("goals: accepted operation snapshot attribution does not match admission")
		}
	} else {
		if d.Outcome != seam.GoalBoundaryJoinInbox && d.Outcome != seam.GoalBoundaryContinueReady {
			return fmt.Errorf("goals: accepted operation has no matching goal snapshot or eligible inbox join")
		}
		if admission.GoalRevision != 0 {
			var valid bool
			if d.Outcome == seam.GoalBoundaryContinueReady {
				valid = s.validMultiGoalJoinAdmission(g, d, admission)
			} else {
				valid = s.validJoinedOperationAdmission(g, d, admission)
			}
			if !valid {
				return fmt.Errorf("goals: joined operation has no matching snapshot, command receipt, or explicit multi-goal selection")
			}
		}
	}
	if d.Admission != nil {
		if *d.Admission == admission {
			return nil
		}
		return fmt.Errorf("goals: continuation decision already has a different admission")
	}
	if !hasSnapshot && g.body.State != seam.GoalActive {
		s.logEvent("goal control admission superseded before capture", "goal_id", admission.GoalID,
			"goal_revision", admission.GoalRevision, "decision_id", admission.DecisionID,
			"operation_id", admission.OperationID, "state", g.body.State)
		return nil
	}
	g.body.Decisions[idx].Admission = &admission
	return s.save(g)
}

func (s *Store) boundInboxFor(decision seam.OpaqueID) (seam.OpaqueID, bool) {
	for item, b := range s.ops.bindings {
		if b.DecisionID == decision {
			return item, true
		}
	}
	return "", false
}

func (s *Store) AttributeUsageAttempt(ctx context.Context, goalID seam.OpaqueID, revision uint64, attempt seam.OpaqueID, role string) error {
	if goalID == "" || attempt == "" || (role != "primary" && role != "delegated") {
		return fmt.Errorf("goals: exact goal, attempt, and supported work role required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	goals, err := s.all()
	if err != nil {
		return err
	}
	var target *goal
	var conflict bool
	for _, g := range goals {
		if g.id() == goalID {
			target = g
		}
		for _, m := range g.body.Memberships {
			if m.AttemptID == attempt && (g.id() != goalID || m.GoalRevision != revision || m.WorkRole != role) {
				conflict = true
			}
		}
	}
	if target == nil {
		return fmt.Errorf("goals: goal %s does not exist", goalID)
	}
	if _, ok := target.specAt(revision); !ok {
		return fmt.Errorf("goals: goal %s has no revision %d", goalID, revision)
	}
	now := time.Now().UTC()
	if conflict {
		target.body.Unallocated = append(target.body.Unallocated, unallocatedRecord{AttemptID: attempt,
			Reason: "attempt already has another explicit goal attribution", ObservedAt: now})
		if err = s.save(target); err != nil {
			return err
		}
		return fmt.Errorf("goals: usage attempt already has a different explicit goal attribution; it remains unallocated here")
	}
	for _, m := range target.body.Memberships {
		if m.AttemptID == attempt {
			return nil
		}
	}
	target.body.Memberships = append(target.body.Memberships, membershipRecord{AttemptID: attempt, GoalRevision: revision, WorkRole: role, LinkedAt: now})
	return s.save(target)
}

// findChild locates a child work origin across all goals.
func findChild(goals []*goal, origin seam.OpaqueID) (*goal, int) {
	for _, g := range goals {
		for i, c := range g.body.Children {
			if c.WorkOriginID == origin {
				return g, i
			}
		}
	}
	return nil, -1
}

func (s *Store) LinkGoalChildOrigin(ctx context.Context, goalID seam.OpaqueID, revision uint64, origin seam.OpaqueID) error {
	if goalID == "" || origin == "" {
		return fmt.Errorf("goals: exact goal and child work origin required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.linkChild(goalID, revision, "", origin)
}

// linkChild records a child origin on its goal; the caller holds s.mu.
func (s *Store) linkChild(goalID seam.OpaqueID, revision uint64, parent, origin seam.OpaqueID) error {
	_, err := s.linkChildRecord(goalID, childRecord{WorkOriginID: origin, GoalRevision: revision, ParentOperationID: parent})
	return err
}

// linkChildRecord adds link as an outstanding child of the goal and reports
// whether it was added. The same link again is not a change; a link to another
// goal, parent operation, revision or kind is an error, never a relink.
func (s *Store) linkChildRecord(goalID seam.OpaqueID, link childRecord) (bool, error) {
	goals, err := s.all()
	if err != nil {
		return false, err
	}
	if owner, idx := findChild(goals, link.WorkOriginID); owner != nil {
		c := owner.body.Children[idx]
		if owner.id() != goalID {
			return false, fmt.Errorf("goals: child work origin already belongs to another goal")
		}
		if link.ParentOperationID != "" && (c.GoalRevision != link.GoalRevision || c.ParentOperationID != link.ParentOperationID) ||
			c.Kind != link.Kind || c.JobAttemptID != link.JobAttemptID {
			return false, fmt.Errorf("goals: child origin already has different goal provenance")
		}
		return false, nil
	}
	g, err := s.load(goalID)
	if err != nil {
		return false, err
	}
	if _, ok := g.specAt(link.GoalRevision); !ok {
		return false, fmt.Errorf("goals: goal %s has no revision %d", goalID, link.GoalRevision)
	}
	if g.body.State != seam.GoalActive {
		s.logEvent("goal refused new child work", "receipt", true, "goal_id", goalID, "goal_state", g.body.State, "origin", link.WorkOriginID,
			"parent_operation_id", link.ParentOperationID, "cause", "goal_not_active", "effect", "child not admitted; resume the goal to start new work")
		return false, refuse(seam.CodeJobConflict, "goals: goal is %s; new child work is not admitted until it is resumed", g.body.State)
	}
	link.State, link.LinkedAt = "outstanding", time.Now().UTC()
	g.body.Children = append(g.body.Children, link)
	return true, s.save(g)
}

// LinkGoalChildOriginToParentOperation binds an admitted child work origin to the exact parent
// provider operation snapshot.
func (s *Store) LinkGoalChildOriginToParentOperation(ctx context.Context, parentOperationID, origin seam.OpaqueID) (seam.GoalExecutionSnapshot, bool, error) {
	if parentOperationID == "" || origin == "" {
		return seam.GoalExecutionSnapshot{}, false, fmt.Errorf("goals: exact parent operation and child origin required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.linkChildToParent(parentOperationID, origin)
}

func (s *Store) linkChildToParent(parentOperationID, origin seam.OpaqueID) (seam.GoalExecutionSnapshot, bool, error) {
	parent, found, _, err := s.linkRecordToParent(parentOperationID, childRecord{WorkOriginID: origin})
	return parent, found, err
}

// linkRecordToParent links a child to the goal of the exact parent operation
// snapshot. It reports the snapshot, whether the parent runs under a goal, and
// whether this call added the link. The caller holds s.mu.
func (s *Store) linkRecordToParent(parentOperationID seam.OpaqueID, link childRecord) (seam.GoalExecutionSnapshot, bool, bool, error) {
	parent, found, err := s.snapshotFor(parentOperationID)
	if err != nil {
		return seam.GoalExecutionSnapshot{}, false, false, err
	}
	if !found {
		if _, selected := s.ops.selections[parentOperationID]; selected {
			return seam.GoalExecutionSnapshot{}, false, false, nil
		}
		return seam.GoalExecutionSnapshot{}, false, false, fmt.Errorf("goals: parent operation %s has no goal selection result", parentOperationID)
	}
	if parent.WorkRole != "primary" && parent.WorkRole != "delegated" {
		return seam.GoalExecutionSnapshot{}, false, false, fmt.Errorf("goals: parent snapshot has unsupported work role")
	}
	link.GoalRevision, link.ParentOperationID = parent.GoalRevision, parentOperationID
	added, err := s.linkChildRecord(parent.GoalID, link)
	if err != nil {
		return seam.GoalExecutionSnapshot{}, false, false, err
	}
	return parent, true, added, nil
}

// RecordGoalChildOriginOutcome records exact terminal child evidence.
func (s *Store) RecordGoalChildOriginOutcome(ctx context.Context, goalID, origin seam.OpaqueID, state string, observed time.Time) error {
	if goalID == "" || origin == "" || (state != "completed" && state != "failed" && state != "canceled" && state != "interrupted" && state != "settled") {
		return fmt.Errorf("goals: exact child origin and observed terminal state required")
	}
	if observed.IsZero() {
		observed = time.Now().UTC()
	}
	return s.mutate(goalID, func(g *goal) error {
		for i := range g.body.Children {
			c := &g.body.Children[i]
			if c.WorkOriginID != origin {
				continue
			}
			if c.State == "outstanding" {
				c.State, c.ObservedAt = state, observed.UTC()
				return nil
			}
			if c.State != state {
				return fmt.Errorf("goals: child origin already has a different terminal observation")
			}
			return nil
		}
		return fmt.Errorf("goals: goal %s has no child origin %s", goalID, origin)
	})
}

func (s *Store) RecordGoalCancellation(ctx context.Context, observation seam.GoalCancellationObservation) error {
	if observation.GoalID == "" || observation.OperationID == "" || observation.State == "" {
		return fmt.Errorf("goals: exact goal, operation, and observed cancellation state required")
	}
	if observation.ObservedAt.IsZero() {
		observation.ObservedAt = time.Now().UTC()
	}
	return s.mutate(observation.GoalID, func(g *goal) error {
		for i := range g.body.Cancellations {
			old := &g.body.Cancellations[i]
			if old.OperationID != observation.OperationID {
				continue
			}
			if old.State == observation.State && old.Cause == observation.Cause {
				return nil
			}
			if old.State != "dispatch_pending" && old.State != "requested" {
				return fmt.Errorf("goals: cancellation observation already has a terminal result")
			}
			*old = observation
			settleReceiptCancellations(g)
			return nil
		}
		g.body.Cancellations = append(g.body.Cancellations, observation)
		settleReceiptCancellations(g)
		return nil
	})
}

var _ seam.GoalContinuationAuthority = (*Store)(nil)
var _ seam.GoalUsageMembershipWriter = (*Store)(nil)
var _ seam.GoalCancellationObserver = (*Store)(nil)
