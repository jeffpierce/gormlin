package goals

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// captureInheritedGoalExecution gives a child operation its parent's goal
// attribution. The caller holds the operation's lock (CaptureGoalExecution).
func (s *Store) captureInheritedGoalExecution(request seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	if request.InheritedParentOperationID == "" || request.InheritedWorkOriginID == "" || request.WorkRole != "delegated" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: inherited child capture needs exact parent, work origin, and delegated role")
	}
	parent, found, err := s.snapshotFor(request.InheritedParentOperationID)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if !found {
		if request.ExplicitGoalID != "" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: explicit child goal requires a parent goal snapshot")
		}
		sel, ok := s.ops.selection(request.InheritedParentOperationID)
		if !ok {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: parent goal selection unavailable for operation %s", request.InheritedParentOperationID)
		}
		if sel.WorkRole != "primary" && sel.WorkRole != "delegated" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: parent goal selection has an invalid work role")
		}
		if sel.WorkRole == "delegated" {
			if sel.Reason != "inherited_parent_not_goal_attributed" && sel.Reason != "dag_run_without_agent_caller" {
				return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: delegated parent has an invalid non-selected goal disposition")
			}
			if err = s.requireSelectionLineage(request.InheritedParentOperationID); err != nil {
				return seam.GoalExecutionCaptureReply{}, err
			}
		}
		const reason = "inherited_parent_not_goal_attributed"
		rec := s.recordSelection(request, reason)
		rec.ParentOperationID, rec.WorkOriginID, rec.HasLineage = request.InheritedParentOperationID, request.InheritedWorkOriginID, true
		s.ops.putSelection(request.OperationID, rec)
		return seam.GoalExecutionCaptureReply{Reason: reason}, nil
	}
	child, ok := s.childOf(request.InheritedWorkOriginID)
	if !ok {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: child work origin %s is not linked to a goal", request.InheritedWorkOriginID)
	}
	if child.parent != request.InheritedParentOperationID || request.ExplicitGoalID != "" && child.goal != request.ExplicitGoalID {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: child work origin does not match exact inherited parent attribution")
	}
	owner, err := s.load(child.goal)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if parent.GoalID != child.goal || parent.GoalRevision != child.revision ||
		parent.StandingAgentID != owner.body.StandingAgentID {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: inherited child origin does not match the parent snapshot")
	}
	snapshot := parent
	snapshot.OperationID = request.OperationID
	snapshot.ConversationID = request.ConversationID
	snapshot.WorkRole = "delegated"
	snapshot.ParentOperationID = request.InheritedParentOperationID
	snapshot.WorkOriginID = request.InheritedWorkOriginID
	snapshot.CapturedAt = time.Now().UTC()
	s.ops.putSnapshot(snapshot)
	_ = s.recordChildConversation(child.goal, request.InheritedWorkOriginID, request.ConversationID, "delegated_capture") // failures are logged and retried from the saved assignment
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: snapshot}, nil
}

type childLink struct {
	goal, parent seam.OpaqueID
	revision     uint64
}

// childOf finds the goal a child work origin is linked to.
func (s *Store) childOf(origin seam.OpaqueID) (childLink, bool) {
	goals, err := s.all()
	if err != nil {
		return childLink{}, false
	}
	if g, idx := findChild(goals, origin); g != nil {
		c := g.body.Children[idx]
		return childLink{goal: g.id(), parent: c.ParentOperationID, revision: c.GoalRevision}, true
	}
	return childLink{}, false
}

func (s *Store) requireSelectionLineage(operation seam.OpaqueID) error {
	if sel, ok := s.ops.selection(operation); ok && sel.HasLineage && sel.ParentOperationID != "" && sel.WorkOriginID != "" {
		return nil
	}
	if src, ok := s.ops.dagSource(operation); ok && src.RunID != "" && src.WorkOriginID != "" {
		return nil
	}
	return fmt.Errorf("goals: delegated parent selection lineage unavailable for operation %s", operation)
}
