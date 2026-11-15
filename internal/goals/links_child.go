// links_child.go owns how a goal links its child work origins: finding a child across goals, linking a child
// to a goal, and linking a child's record to its parent operation. Moved out of links.go, which keeps the
// continuation admission, usage attribution, child outcome and cancellation records.

package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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
	files, err := s.jobs()
	if err != nil || files == nil {
		return false, fmt.Errorf("goals: child work identity authority unavailable: %v", err)
	}
	finish, err := files.BeginOwnerOperation(context.Background(), string(link.WorkOriginID))
	if err != nil {
		return false, err
	}
	defer finish()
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
