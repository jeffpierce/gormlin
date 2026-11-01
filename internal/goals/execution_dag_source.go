package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// captureDAGGoalExecution attributes a Jobs worker to the goal of the agent
// that started its run, when there was one. The caller holds s.mu.
func (s *Store) captureDAGGoalExecution(request seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	source := request.DAGSource
	if request.WorkRole != "delegated" || source == nil || source.OperationID != request.OperationID ||
		source.WorkOriginID == "" || source.RunID == "" || source.TaskID == "" || source.AttemptID == "" || source.ParentConversationID == "" || source.ParentStandingAgentID == "" ||
		request.InheritedParentOperationID != "" || request.InheritedWorkOriginID != "" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: qualified Jobs source is incomplete or conflicts with delegated capture")
	}
	if len(request.AmbiguousExplicitGoalIDs) > 0 {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: Jobs worker cannot merge multiple goal wake selections with inherited caller attribution")
	}
	if source.CallerOperationID == "" {
		if request.ExplicitGoalID != "" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: explicit goal does not override a GUI Jobs source without a caller")
		}
		if source.CallerToolCallID != "" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: GUI Jobs source has caller fields")
		}
		s.recordSelection(request, "dag_run_without_agent_caller")
		s.ops.dagSources[request.OperationID] = *source
		return seam.GoalExecutionCaptureReply{Reason: "dag_run_without_agent_caller"}, nil
	}
	if source.CallerToolCallID == "" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: accepted Jobs caller tuple is incomplete")
	}
	parent, found, err := s.snapshotFor(source.CallerOperationID)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if found {
		if parent.ConversationID != source.ParentConversationID {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: Jobs caller snapshot differs from its accepted parent coordinates")
		}
		if request.ExplicitGoalID != "" && request.ExplicitGoalID != parent.GoalID {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: Jobs caller snapshot differs from the explicit goal wake")
		}
		linked, ok, err := s.linkChildToParent(source.CallerOperationID, source.WorkOriginID)
		if err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if !ok {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: selected Jobs caller did not link its worker origin")
		}
		linked.OperationID, linked.ConversationID, linked.WorkRole = request.OperationID, request.ConversationID, "delegated"
		linked.ParentOperationID, linked.WorkOriginID, linked.CapturedAt = source.CallerOperationID, source.WorkOriginID, time.Now().UTC()
		s.ops.snapshots[linked.OperationID] = linked
		s.ops.dagSources[request.OperationID] = *source
		return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: linked}, nil
	}
	sel, ok := s.ops.selections[source.CallerOperationID]
	if !ok {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: accepted Jobs caller %s has no goal selection", source.CallerOperationID)
	}
	if request.ExplicitGoalID != "" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: explicit goal does not override a non-selected Jobs caller")
	}
	if sel.StandingAgentID != source.ParentStandingAgentID || sel.ConversationID != source.ParentConversationID ||
		sel.WorkRole != "primary" && sel.WorkRole != "delegated" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: Jobs caller selection differs from its accepted parent coordinates")
	}
	if sel.WorkRole == "delegated" {
		if sel.Reason != "inherited_parent_not_goal_attributed" && sel.Reason != "dag_run_without_agent_caller" {
			return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: delegated Jobs caller has an invalid no-goal disposition")
		}
		if err = s.requireSelectionLineage(source.CallerOperationID); err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
	}
	s.recordSelection(request, "inherited_parent_not_goal_attributed")
	s.ops.dagSources[request.OperationID] = *source
	return seam.GoalExecutionCaptureReply{Reason: "inherited_parent_not_goal_attributed"}, nil
}

// GoalExecutionForDAGWorkOrigin resolves the selected snapshot linked to this
// exact DAG run and child work origin. A producer resource ID is a run ID,
// never a provider operation ID.
func (s *Store) GoalExecutionForDAGWorkOrigin(ctx context.Context, runID, origin seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	if runID == "" || origin == "" {
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: exact DAG run and work origin required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	child, ok := s.childOf(origin)
	if !ok {
		return seam.GoalExecutionCaptureReply{}, nil
	}
	var best seam.GoalExecutionSnapshot
	sawSource := false
	for op, src := range s.ops.dagSources {
		if src.RunID != runID || src.WorkOriginID != origin || src.CallerOperationID != child.parent {
			continue
		}
		sawSource = true
		snap, found, err := s.snapshotFor(op)
		if err != nil {
			return seam.GoalExecutionCaptureReply{}, err
		}
		if !found || snap.GoalID != child.goal || snap.GoalRevision != child.revision || snap.ParentOperationID != child.parent || snap.WorkRole != "delegated" {
			continue
		}
		if best.OperationID == "" || snap.CapturedAt.After(best.CapturedAt) {
			best = snap
		}
	}
	if best.OperationID == "" {
		if !sawSource {
			// No worker snapshot in this process: the run was submitted before
			// a restart. The goal file's link to the origin is the durable record.
			reply, err := s.childOriginExecutionLocked("", origin)
			if err != nil || reply.Selected {
				return reply, err
			}
		}
		return seam.GoalExecutionCaptureReply{}, fmt.Errorf("goals: linked DAG work origin has no selected worker snapshot")
	}
	return seam.GoalExecutionCaptureReply{Selected: true, Snapshot: best}, nil
}
